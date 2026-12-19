package session

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"sync"
	"time"

	"terminal-use-go/internal/terminal"
)

var ErrUnknown = errors.New("unknown session")
var ErrManagerClosed = errors.New("session manager closed")
var ErrCapacity = errors.New("session capacity reached")

type Options struct {
	MaxSessions        int
	IdleKill           time.Duration
	TombstoneRetention time.Duration
	SweepInterval      *time.Duration
	Now                func() time.Time
	KeepAlive          bool
}

type Tombstone struct {
	ID          int
	Reason      string
	At          time.Time
	ExpiresAt   time.Time
	Label       string
	Exit        *terminal.Result
	FinalScreen []string
	config      terminal.Config
}

type Manager struct {
	mu            sync.Mutex
	createGate    chan struct{}
	sessions      map[int]*Session
	tombstones    map[int]Tombstone
	nextID        int
	options       Options
	sweepInterval time.Duration
	stop          chan struct{}
	changed       chan struct{}
	stopped       chan struct{}
	closed        bool
	cleanup       sync.WaitGroup
	closeErr      error
	backgroundErr error
}

type Session struct {
	manager           *Manager
	id                int
	label             string
	config            terminal.Config
	term              *terminal.Terminal
	created, activity time.Time
	op                chan struct{}
	retired           chan struct{}
}

type Descriptor struct {
	ID                    int
	Label                 string
	Shell, Cwd, Theme     string
	CommandText           *string
	PID                   int
	Cols, Rows            int
	Created, LastActivity time.Time
	Command               bool
	Exited                bool
	Result                *terminal.Result
}

func New(options Options) (*Manager, error) {
	if options.MaxSessions == 0 {
		options.MaxSessions = 50
	}
	if options.IdleKill == 0 {
		options.IdleKill = 6 * time.Hour
	}
	if options.TombstoneRetention == 0 {
		options.TombstoneRetention = 30 * 24 * time.Hour
	}
	interval := 30 * time.Minute
	if options.SweepInterval != nil {
		interval = *options.SweepInterval
	}
	if options.MaxSessions < 1 || options.IdleKill < 0 || options.TombstoneRetention < 0 || interval < 0 {
		return nil, errors.New("invalid session manager options")
	}
	if options.Now == nil {
		options.Now = time.Now
	}
	m := &Manager{sessions: make(map[int]*Session), tombstones: make(map[int]Tombstone), nextID: 1, options: options, sweepInterval: interval, stop: make(chan struct{}), changed: make(chan struct{}), stopped: make(chan struct{}), createGate: make(chan struct{}, 1)}
	m.createGate <- struct{}{}
	go m.sweeper()
	return m, nil
}

func (m *Manager) sweeper() {
	defer close(m.stopped)
	if m.sweepInterval == 0 {
		<-m.stop
		return
	}
	ticker := time.NewTicker(m.sweepInterval)
	defer ticker.Stop()
	for {
		select {
		case <-m.stop:
			return
		case <-ticker.C:
			if err := m.Sweep(); err != nil && !errors.Is(err, ErrManagerClosed) {
				m.mu.Lock()
				m.backgroundErr = errors.Join(m.backgroundErr, err)
				m.mu.Unlock()
			}
		}
	}
}

func cloneConfig(config terminal.Config) terminal.Config {
	if config.Command != nil {
		value := *config.Command
		config.Command = &value
	}
	if config.Env != nil {
		env := make(map[string]string, len(config.Env))
		for k, v := range config.Env {
			env[k] = v
		}
		config.Env = env
	}
	return config
}

func normalizeConfig(config terminal.Config) (terminal.Config, error) {
	config = cloneConfig(config)
	if config.Shell == "" {
		config.Shell = terminal.DefaultShell()
	}
	if config.Cwd == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return config, err
		}
		config.Cwd = cwd
	}
	if config.Cols == 0 {
		config.Cols = 120
	}
	if config.Rows == 0 {
		config.Rows = 30
	}
	if config.Scrollback == 0 {
		config.Scrollback = 5000
	}
	if config.Theme == "" {
		config.Theme = "dark"
	}
	return config, nil
}

func (m *Manager) start(ctx context.Context, config terminal.Config) (*terminal.Terminal, error) {
	if ctx == nil {
		return nil, errors.New("context is required")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	term, err := terminal.Start(config)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, errors.Join(err, term.Close())
	}
	return term, nil
}

func newSession(m *Manager, id int, label string, config terminal.Config, term *terminal.Terminal) *Session {
	now := m.options.Now()
	s := &Session{manager: m, id: id, label: label, config: cloneConfig(config), term: term, created: now, activity: now, op: make(chan struct{}, 1), retired: make(chan struct{})}
	s.op <- struct{}{}
	return s
}

func (m *Manager) protected(s *Session) bool {
	return m.options.KeepAlive && s.config.Command == nil
}

func (m *Manager) oldestEvictableLocked() *Session {
	var oldest *Session
	for _, s := range m.sessions {
		if m.protected(s) {
			continue
		}
		if oldest == nil || s.activity.Before(oldest.activity) || (s.activity.Equal(oldest.activity) && s.id < oldest.id) {
			oldest = s
		}
	}
	return oldest
}

func (m *Manager) capacityErrorLocked() error {
	return fmt.Errorf("%w: all %d live sessions are protected by keep-alive; destroy a session before adding another", ErrCapacity, len(m.sessions))
}

func (m *Manager) ensureCapacityLocked() error {
	if len(m.sessions) < m.options.MaxSessions {
		return nil
	}
	if m.oldestEvictableLocked() == nil {
		return m.capacityErrorLocked()
	}
	return nil
}

func (m *Manager) evictLocked() (*Session, error) {
	if len(m.sessions) < m.options.MaxSessions {
		return nil, nil
	}
	oldest := m.oldestEvictableLocked()
	if oldest == nil {
		return nil, m.capacityErrorLocked()
	}
	m.retireLocked(oldest, "evicted", nil, nil)
	return oldest, nil
}

func (m *Manager) retireLocked(s *Session, reason string, result *terminal.Result, screen []string) {
	delete(m.sessions, s.id)
	close(s.retired)
	m.tombstones[s.id] = Tombstone{ID: s.id, Reason: reason, At: m.options.Now(), Label: s.label, Exit: result, FinalScreen: screen, config: cloneConfig(s.config)}
	m.signalLocked()
}

func (m *Manager) acquireCreate(ctx context.Context) error {
	if ctx == nil {
		return errors.New("context is required")
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-m.stop:
		return ErrManagerClosed
	case <-m.createGate:
		return nil
	}
}

func (m *Manager) Create(ctx context.Context, config terminal.Config, label string) (*Session, error) {
	if err := m.acquireCreate(ctx); err != nil {
		return nil, err
	}
	defer func() { m.createGate <- struct{}{} }()
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, ErrManagerClosed
	}
	m.mu.Unlock()
	config, err := normalizeConfig(config)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	if err := m.ensureCapacityLocked(); err != nil {
		m.mu.Unlock()
		return nil, err
	}
	m.mu.Unlock()
	term, err := m.start(ctx, config)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		_ = term.Close()
		return nil, ErrManagerClosed
	}
	evicted, err := m.evictLocked()
	if err != nil {
		m.mu.Unlock()
		_ = term.Close()
		return nil, err
	}
	id := m.nextID
	m.nextID++
	s := newSession(m, id, label, config, term)
	m.sessions[id] = s
	m.signalLocked()
	m.mu.Unlock()
	go m.observe(s, term)
	if evicted != nil {
		if err := evicted.term.Close(); err != nil {
			return s, fmt.Errorf("close evicted session: %w", err)
		}
	}
	return s, nil
}

func (m *Manager) observe(s *Session, term *terminal.Terminal) {
	for {
		activity := term.Activity()
		select {
		case <-m.stop:
			return
		case <-s.retired:
			return
		case <-activity:
			m.mu.Lock()
			if m.sessions[s.id] == s && s.term == term {
				s.activity = m.options.Now()
			}
			m.mu.Unlock()
		case <-term.Done():
			result, _ := term.Wait(context.Background())
			screen := term.Screen()
			m.mu.Lock()
			if m.sessions[s.id] == s && s.term == term && s.config.Command == nil {
				m.retireLocked(s, "shell-exit", &result, screen)
			}
			m.mu.Unlock()
			return
		}
	}
}

// Prepare resolves a session; on shell revival it returns a reason, and the
// triggering operation must be sent again by the caller.
func (m *Manager) Prepare(ctx context.Context, id int) (*Session, *Tombstone, error) {
	if ctx == nil {
		return nil, nil, errors.New("context is required")
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	// Existing sessions do not need the create gate, so unrelated work can proceed.
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, nil, ErrManagerClosed
	}
	if s := m.sessions[id]; s != nil {
		select {
		case <-s.term.Done():
			if s.config.Command != nil {
				s.activity = m.options.Now()
				m.mu.Unlock()
				return s, nil, nil
			}
		default:
			s.activity = m.options.Now()
			m.mu.Unlock()
			return s, nil, nil
		}
	}
	m.mu.Unlock()
	if err := m.acquireCreate(ctx); err != nil {
		return nil, nil, err
	}
	defer func() { m.createGate <- struct{}{} }()
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, nil, ErrManagerClosed
	}
	if s := m.sessions[id]; s != nil {
		term := s.term
		select {
		case <-term.Done():
			if s.config.Command == nil {
				m.mu.Unlock()
				result, _ := term.Wait(context.Background())
				screen := term.Screen()
				m.mu.Lock()
				if m.sessions[id] == s && s.term == term {
					m.retireLocked(s, "shell-exit", &result, screen)
				}
			} else {
				s.activity = m.options.Now()
				m.mu.Unlock()
				return s, nil, nil
			}
		default:
			s.activity = m.options.Now()
			m.mu.Unlock()
			return s, nil, nil
		}
	}
	tomb, ok := m.tombstones[id]
	if !ok {
		m.mu.Unlock()
		return nil, nil, fmt.Errorf("%w: %d", ErrUnknown, id)
	}
	if tomb.config.Command != nil {
		m.mu.Unlock()
		return nil, nil, fmt.Errorf("command session %d was %s and cannot restart automatically", id, tomb.Reason)
	}
	if err := m.ensureCapacityLocked(); err != nil {
		m.mu.Unlock()
		return nil, nil, fmt.Errorf("revive session %d: %w", id, err)
	}
	m.mu.Unlock()
	term, err := m.start(ctx, tomb.config)
	if err != nil {
		return nil, nil, err
	}
	m.mu.Lock()
	current, exists := m.tombstones[id]
	if m.closed || !exists || current.At != tomb.At || current.Reason != tomb.Reason {
		m.mu.Unlock()
		_ = term.Close()
		return nil, nil, ErrUnknown
	}
	evicted, err := m.evictLocked()
	if err != nil {
		m.mu.Unlock()
		_ = term.Close()
		return nil, nil, fmt.Errorf("revive session %d: %w", id, err)
	}
	delete(m.tombstones, id)
	s := newSession(m, id, tomb.Label, tomb.config, term)
	m.sessions[id] = s
	m.signalLocked()
	m.mu.Unlock()
	go m.observe(s, term)
	if evicted != nil {
		if err := evicted.term.Close(); err != nil {
			return s, &tomb, fmt.Errorf("close evicted session: %w", err)
		}
	}
	return s, &tomb, nil
}

// Observe returns the current instance and a channel closed on lifecycle change.
// The returned terminal may be replaced concurrently; callers must re-observe.
func (m *Manager) Observe(id int) (*Session, *terminal.Terminal, bool, <-chan struct{}, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, nil, false, m.changed, ErrManagerClosed
	}
	if s := m.sessions[id]; s != nil {
		return s, s.term, true, m.changed, nil
	}
	_, known := m.tombstones[id]
	return nil, nil, known, m.changed, nil
}
func (m *Manager) signalLocked() { close(m.changed); m.changed = make(chan struct{}) }

func (s *Session) ID() int { return s.id }

// Use serializes mutating operations for one session without holding the
// manager lock during the callback. Do not call Use recursively.
func (s *Session) Use(ctx context.Context, fn func(*terminal.Terminal) error) error {
	if ctx == nil || fn == nil {
		return errors.New("context and operation are required")
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.retired:
		return ErrUnknown
	case <-s.op:
	}
	defer func() { s.op <- struct{}{} }()
	m := s.manager
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return ErrManagerClosed
	}
	if m.sessions[s.id] != s {
		m.mu.Unlock()
		return ErrUnknown
	}
	term := s.term
	s.activity = m.options.Now()
	m.mu.Unlock()
	return fn(term)
}

// View returns the current instance for reading or waiting without blocking
// input; the instance can be retired concurrently by a reset or destroy.
func (s *Session) View() (*terminal.Terminal, error) {
	m := s.manager
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, ErrManagerClosed
	}
	if m.sessions[s.id] != s {
		return nil, ErrUnknown
	}
	s.activity = m.options.Now()
	return s.term, nil
}

func (s *Session) Resize(ctx context.Context, cols, rows int) error {
	return s.Use(ctx, func(term *terminal.Terminal) error {
		if err := term.Resize(cols, rows); err != nil {
			return err
		}
		w, h := term.Size()
		m := s.manager
		m.mu.Lock()
		if m.sessions[s.id] == s && s.term == term {
			s.config.Cols = w
			s.config.Rows = h
		}
		m.mu.Unlock()
		return nil
	})
}

func (s *Session) SoftReset(ctx context.Context) error {
	return s.Use(ctx, func(term *terminal.Terminal) error { return term.SoftReset(ctx) })
}

type ResetOverrides struct {
	Cols, Rows *int
	Shell, Cwd *string
}

func (s *Session) HardReset(ctx context.Context, override ResetOverrides) error {
	if (override.Cols != nil && (*override.Cols < 1 || *override.Cols > 1000)) || (override.Rows != nil && (*override.Rows < 1 || *override.Rows > 1000)) {
		return errors.New("reset dimensions must be between 1 and 1000")
	}
	if (override.Shell != nil && *override.Shell == "") || (override.Cwd != nil && *override.Cwd == "") {
		return errors.New("reset shell and cwd must not be empty")
	}
	return s.Use(ctx, func(old *terminal.Terminal) error {
		m := s.manager
		m.mu.Lock()
		if m.closed || m.sessions[s.id] != s || s.term != old {
			m.mu.Unlock()
			return ErrUnknown
		}
		m.cleanup.Add(1)
		config := cloneConfig(s.config)
		m.mu.Unlock()
		defer m.cleanup.Done()
		if override.Cols != nil {
			config.Cols = *override.Cols
		}
		if override.Rows != nil {
			config.Rows = *override.Rows
		}
		if override.Shell != nil {
			config.Shell = *override.Shell
		}
		if override.Cwd != nil {
			config.Cwd = *override.Cwd
		}
		fresh, err := m.start(ctx, config)
		if err != nil {
			return err
		}
		m.mu.Lock()
		if err := ctx.Err(); err != nil {
			m.mu.Unlock()
			_ = fresh.Close()
			return err
		}
		if m.closed || m.sessions[s.id] != s || s.term != old {
			m.mu.Unlock()
			_ = fresh.Close()
			return ErrUnknown
		}
		s.term = fresh
		m.signalLocked()
		s.config = cloneConfig(config)
		s.activity = m.options.Now()
		m.mu.Unlock()
		go m.observe(s, fresh)
		return old.Close()
	})
}

func (m *Manager) Destroy(id int) error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return ErrManagerClosed
	}
	s := m.sessions[id]
	if s == nil {
		if _, ok := m.tombstones[id]; ok {
			delete(m.tombstones, id)
			m.signalLocked()
			m.mu.Unlock()
			return nil
		}
		m.mu.Unlock()
		return fmt.Errorf("%w: %d", ErrUnknown, id)
	}
	delete(m.sessions, id)
	close(s.retired)
	delete(m.tombstones, id)
	m.signalLocked()
	term := s.term
	m.cleanup.Add(1)
	m.mu.Unlock()
	defer m.cleanup.Done()
	return term.Close()
}

func (m *Manager) List() []Descriptor {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := make([]Descriptor, 0, len(m.sessions))
	for _, s := range m.sessions {
		cols, rows := s.term.Size()
		d := Descriptor{ID: s.id, Label: s.label, Shell: s.config.Shell, Cwd: s.config.Cwd, Theme: s.config.Theme, CommandText: cloneConfig(s.config).Command, PID: s.term.PID(), Cols: cols, Rows: rows, Created: s.created, LastActivity: s.activity, Command: s.config.Command != nil}
		select {
		case <-s.term.Done():
			result, _ := s.term.Wait(context.Background())
			d.Exited = true
			d.Result = &result
		default:
		}
		list = append(list, d)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	return list
}

func (m *Manager) Tombstones() []Tombstone {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Tombstone, 0, len(m.tombstones))
	for _, t := range m.tombstones {
		t.FinalScreen = append([]string(nil), t.FinalScreen...)
		t.ExpiresAt = t.At.Add(m.options.TombstoneRetention)
		if t.Exit != nil {
			result := *t.Exit
			t.Exit = &result
		}
		t.config = terminal.Config{}
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (m *Manager) Sweep() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return ErrManagerClosed
	}
	now := m.options.Now()
	var retired []*terminal.Terminal
	for _, s := range m.sessions {
		if m.protected(s) {
			continue
		}
		if now.Sub(s.activity) > m.options.IdleKill {
			m.retireLocked(s, "idle-killed", nil, nil)
			retired = append(retired, s.term)
		}
	}
	for id, t := range m.tombstones {
		if now.Sub(t.At) > m.options.TombstoneRetention {
			delete(m.tombstones, id)
			m.signalLocked()
		}
	}
	m.cleanup.Add(1)
	m.mu.Unlock()
	defer m.cleanup.Done()
	var err error
	for _, term := range retired {
		err = errors.Join(err, term.Close())
	}
	return err
}

func (m *Manager) Close() error {
	<-m.createGate
	defer func() { m.createGate <- struct{}{} }()
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		<-m.stopped
		return m.closeErr
	}
	m.closed = true
	m.signalLocked()
	close(m.stop)
	terms := make([]*terminal.Terminal, 0, len(m.sessions))
	for _, s := range m.sessions {
		close(s.retired)
		terms = append(terms, s.term)
	}
	clear(m.sessions)
	clear(m.tombstones)
	m.mu.Unlock()
	var err error
	for _, term := range terms {
		err = errors.Join(err, term.Close())
	}
	<-m.stopped
	m.cleanup.Wait()
	m.mu.Lock()
	err = errors.Join(err, m.backgroundErr)
	m.mu.Unlock()
	m.closeErr = err
	return err
}
