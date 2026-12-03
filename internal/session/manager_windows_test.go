package session

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"terminal-use-go/internal/terminal"
)

func newTestManager(t *testing.T, opts Options) *Manager {
	t.Helper()
	m, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := m.Close(); err != nil {
			t.Error(err)
		}
	})
	return m
}

func waitExit(t *testing.T, term *terminal.Terminal) terminal.Result {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	result, err := term.Wait(ctx)
	if err != nil || result.Err != nil {
		t.Fatalf("wait result=%+v err=%v", result, err)
	}
	return result
}

func waitContains(t *testing.T, term *terminal.Terminal, text string) {
	t.Helper()
	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		for _, line := range term.Screen() {
			if strings.Contains(line, text) {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("screen missing %q: %q", text, term.Screen())
}

func TestCommandSessionHardReset(t *testing.T) {
	m := newTestManager(t, Options{})
	command := `echo p1-session-42 & exit /b 3`
	s, err := m.Create(context.Background(), terminal.Config{Shell: "cmd.exe", Command: &command}, "command")
	if err != nil {
		t.Fatal(err)
	}
	old, err := s.View()
	if err != nil {
		t.Fatal(err)
	}
	if got := waitExit(t, old); got.ExitCode != 3 {
		t.Fatalf("exit=%+v", got)
	}
	waitContains(t, old, "p1-session-42")
	same, revived, err := m.Prepare(context.Background(), s.ID())
	if err != nil || same != s || revived != nil {
		t.Fatalf("command prepare=%v %v %v", same, revived, err)
	}
	if err = s.Use(context.Background(), func(term *terminal.Terminal) error { return term.TypeText(context.Background(), "x") }); !errors.Is(err, terminal.ErrClosed) {
		t.Fatalf("write after exit=%v", err)
	}
	invalidRows := 0
	if err = s.HardReset(context.Background(), ResetOverrides{Rows: &invalidRows}); err == nil {
		t.Fatal("reset accepted zero rows")
	}
	invalid := filepath.Join(t.TempDir(), "missing")
	if err = s.HardReset(context.Background(), ResetOverrides{Cwd: &invalid}); err == nil {
		t.Fatal("reset accepted invalid directory")
	}
	afterFail, err := s.View()
	if err != nil || afterFail != old {
		t.Fatal("failed reset replaced the prior terminal")
	}
	rows := 20
	if err = s.HardReset(context.Background(), ResetOverrides{Rows: &rows}); err != nil {
		t.Fatal(err)
	}
	fresh, err := s.View()
	if err != nil || fresh == old || fresh.PID() == old.PID() {
		t.Fatalf("hard reset did not replace process: %v", err)
	}
	if result := waitExit(t, fresh); result.ExitCode != 3 {
		t.Fatalf("reset exit=%+v", result)
	}
	if _, h := fresh.Size(); h != 20 {
		t.Fatalf("reset height=%d", h)
	}
	waitContains(t, fresh, "p1-session-42")
	if err = m.Destroy(s.ID()); err != nil {
		t.Fatal(err)
	}
	if _, _, err = m.Prepare(context.Background(), s.ID()); !errors.Is(err, ErrUnknown) {
		t.Fatalf("destroyed lookup=%v", err)
	}
}

func TestShellExitRespawnsSameID(t *testing.T) {
	m := newTestManager(t, Options{})
	s, err := m.Create(context.Background(), terminal.Config{Shell: "cmd.exe"}, "shell")
	if err != nil {
		t.Fatal(err)
	}
	old, err := s.View()
	if err != nil {
		t.Fatal(err)
	}
	waitContains(t, old, ">")
	if err = s.Use(context.Background(), func(term *terminal.Terminal) error {
		return term.TypeText(context.Background(), "echo p1-before-exit\nexit\n")
	}); err != nil {
		t.Fatal(err)
	}
	waitExit(t, old)
	fresh, reason, err := m.Prepare(context.Background(), s.ID())
	if err != nil {
		t.Fatal(err)
	}
	if reason == nil || reason.Reason != "shell-exit" || !strings.Contains(strings.Join(reason.FinalScreen, "\n"), "p1-before-exit") {
		t.Fatalf("revival=%+v", reason)
	}
	if fresh.ID() != s.ID() || fresh == s {
		t.Fatal("session not revived under same ID")
	}
	if err = s.Use(context.Background(), func(*terminal.Terminal) error { return nil }); !errors.Is(err, ErrUnknown) {
		t.Fatalf("retired session=%v", err)
	}
	current, err := fresh.View()
	if err != nil {
		t.Fatal(err)
	}
	waitContains(t, current, ">")
	if err = fresh.Use(context.Background(), func(term *terminal.Terminal) error {
		return term.TypeText(context.Background(), "echo p1-revived-42\n")
	}); err != nil {
		t.Fatal(err)
	}
	waitContains(t, current, "p1-revived-42")
}

func TestConcurrentSessionOperations(t *testing.T) {
	m := newTestManager(t, Options{})
	a, err := m.Create(context.Background(), terminal.Config{Shell: "cmd.exe"}, "a")
	if err != nil {
		t.Fatal(err)
	}
	b, err := m.Create(context.Background(), terminal.Config{Shell: "cmd.exe"}, "b")
	if err != nil {
		t.Fatal(err)
	}
	entered := make(chan int, 2)
	release := make(chan struct{})
	results := make(chan error, 2)
	for _, s := range []*Session{a, b} {
		go func(s *Session) {
			results <- s.Use(context.Background(), func(*terminal.Terminal) error { entered <- s.ID(); <-release; return nil })
		}(s)
	}
	for i := 0; i < 2; i++ {
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			close(release)
			t.Fatal("different sessions blocked each other")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := a.Use(ctx, func(*terminal.Terminal) error { return errors.New("should not run") }); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("same-session queue=%v", err)
	}
	close(release)
	for i := 0; i < 2; i++ {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
}

func TestEvictionAndRevival(t *testing.T) {
	var clock atomic.Int64
	clock.Store(time.Now().UnixNano())
	now := func() time.Time { return time.Unix(0, clock.Load()) }
	advance := func() { clock.Add(int64(time.Second)) }
	m := newTestManager(t, Options{MaxSessions: 2, Now: now})
	command := `exit /b 0`
	a, err := m.Create(context.Background(), terminal.Config{Shell: "cmd.exe", Command: &command}, "a")
	if err != nil {
		t.Fatal(err)
	}
	ta, _ := a.View()
	waitExit(t, ta)
	time.Sleep(50 * time.Millisecond)
	advance()
	b, err := m.Create(context.Background(), terminal.Config{Shell: "cmd.exe"}, "b")
	if err != nil {
		t.Fatal(err)
	}
	tb, _ := b.View()
	waitContains(t, tb, ">")
	time.Sleep(50 * time.Millisecond)
	advance()
	if _, _, err = m.Prepare(context.Background(), a.ID()); err != nil {
		t.Fatal(err)
	}
	advance()
	_, err = m.Create(context.Background(), terminal.Config{Shell: "cmd.exe", Command: &command}, "c")
	if err != nil {
		t.Fatal(err)
	}
	if len(m.List()) != 2 || len(m.Tombstones()) != 1 || m.Tombstones()[0].ID != b.ID() || m.Tombstones()[0].Reason != "evicted" {
		t.Fatalf("sessions=%+v tombstones=%+v", m.List(), m.Tombstones())
	}
	if _, _, err = m.Prepare(context.Background(), b.ID()); err != nil {
		t.Fatal(err)
	}
	if len(m.List()) != 2 {
		t.Fatalf("revival exceeded limit: %+v", m.List())
	}
	if _, _, err = m.Prepare(context.Background(), a.ID()); err == nil {
		t.Fatal("evicted command restarted automatically")
	}
}

func TestSweepAndExpiry(t *testing.T) {
	var clock atomic.Int64
	clock.Store(time.Now().UnixNano())
	now := func() time.Time { return time.Unix(0, clock.Load()) }
	m := newTestManager(t, Options{Now: now, IdleKill: time.Hour, TombstoneRetention: 24 * time.Hour})
	command := `exit /b 0`
	s, err := m.Create(context.Background(), terminal.Config{Shell: "cmd.exe", Command: &command}, "")
	if err != nil {
		t.Fatal(err)
	}
	term, _ := s.View()
	waitExit(t, term)
	time.Sleep(50 * time.Millisecond)
	clock.Add(int64(time.Hour))
	if err = m.Sweep(); err != nil {
		t.Fatal(err)
	}
	if len(m.List()) != 1 {
		t.Fatal("session retired exactly at idle threshold")
	}
	clock.Add(1)
	if err = m.Sweep(); err != nil {
		t.Fatal(err)
	}
	tomb := m.Tombstones()
	if len(tomb) != 1 || tomb[0].ID != s.ID() || tomb[0].Reason != "idle-killed" {
		t.Fatalf("tombstones=%+v", tomb)
	}
	clock.Add(int64(25 * time.Hour))
	if err = m.Sweep(); err != nil {
		t.Fatal(err)
	}
	if len(m.Tombstones()) != 0 {
		t.Fatal("expired tombstone retained")
	}
}

func TestSessionManagerShutdown(t *testing.T) {
	m := newTestManager(t, Options{})
	var terms []*terminal.Terminal
	for i := 0; i < 3; i++ {
		s, err := m.Create(context.Background(), terminal.Config{Shell: "cmd.exe"}, fmt.Sprint(i))
		if err != nil {
			t.Fatal(err)
		}
		term, _ := s.View()
		terms = append(terms, term)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	for _, term := range terms {
		select {
		case <-term.Done():
		default:
			t.Fatal("child not reaped")
		}
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Create(context.Background(), terminal.Config{}, ""); !errors.Is(err, ErrManagerClosed) {
		t.Fatalf("create after close=%v", err)
	}
}
func TestConcurrentCreateRespectsLimit(t *testing.T) {
	m := newTestManager(t, Options{MaxSessions: 3})
	const count = 9
	started := make(chan struct{})
	results := make(chan *Session, count)
	errs := make(chan error, count)
	for i := 0; i < count; i++ {
		go func() {
			<-started
			command := `exit /b 0`
			s, err := m.Create(context.Background(), terminal.Config{Shell: "cmd.exe", Command: &command}, "")
			results <- s
			errs <- err
		}()
	}
	close(started)
	seen := make(map[int]bool)
	for i := 0; i < count; i++ {
		s := <-results
		err := <-errs
		if err != nil || s == nil {
			t.Fatalf("concurrent create: %v", err)
		}
		if seen[s.ID()] {
			t.Fatalf("duplicate ID %d", s.ID())
		}
		seen[s.ID()] = true
	}
	if got := len(m.List()); got != 3 {
		t.Fatalf("active sessions=%d", got)
	}
	if got := len(m.Tombstones()); got != count-3 {
		t.Fatalf("tombstones=%d", got)
	}
}

func TestOutputUpdatesActivity(t *testing.T) {
	var clock atomic.Int64
	clock.Store(time.Now().UnixNano())
	now := func() time.Time { return time.Unix(0, clock.Load()) }
	m := newTestManager(t, Options{Now: now})
	s, err := m.Create(context.Background(), terminal.Config{Shell: "cmd.exe"}, "")
	if err != nil {
		t.Fatal(err)
	}
	term, err := s.View()
	if err != nil {
		t.Fatal(err)
	}
	waitContains(t, term, ">")
	clock.Add(int64(time.Minute))
	expected := now()
	if err = term.TypeText(context.Background(), "echo p1-activity-42\n"); err != nil {
		t.Fatal(err)
	}
	waitContains(t, term, "p1-activity-42")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		list := m.List()
		if len(list) == 1 && list[0].LastActivity.Equal(expected) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("output did not update last activity: %+v", m.List())
}

func TestCancelledHardResetKeepsSession(t *testing.T) {
	m := newTestManager(t, Options{})
	s, err := m.Create(context.Background(), terminal.Config{Shell: "cmd.exe"}, "")
	if err != nil {
		t.Fatal(err)
	}
	old, err := s.View()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err = s.HardReset(ctx, ResetOverrides{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled reset=%v", err)
	}
	current, err := s.View()
	if err != nil || current != old {
		t.Fatalf("cancelled reset replaced session: %v", err)
	}
}

func TestCloseRacesWithResetAndDestroy(t *testing.T) {
	for i := 0; i < 12; i++ {
		m, err := New(Options{})
		if err != nil {
			t.Fatal(err)
		}
		s, err := m.Create(context.Background(), terminal.Config{Shell: "cmd.exe"}, "")
		if err != nil {
			t.Fatal(err)
		}
		old, err := s.View()
		if err != nil {
			t.Fatal(err)
		}
		start := make(chan struct{})
		results := make(chan error, 2)
		go func() { <-start; results <- s.HardReset(context.Background(), ResetOverrides{}) }()
		go func() { <-start; results <- m.Destroy(s.ID()) }()
		close(start)
		if err = m.Close(); err != nil {
			t.Fatalf("round %d close=%v", i, err)
		}
		for j := 0; j < 2; j++ {
			err := <-results
			if err != nil && !errors.Is(err, ErrUnknown) && !errors.Is(err, ErrManagerClosed) {
				t.Fatalf("round %d operation=%v", i, err)
			}
		}
		select {
		case <-old.Done():
		default:
			t.Fatalf("round %d old terminal still running", i)
		}
	}
}
func TestCreateAndPrepareRespectCancellationWhileQueued(t *testing.T) {
	m := newTestManager(t, Options{})
	if err := m.acquireCreate(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer func() { m.createGate <- struct{}{} }()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := m.Create(ctx, terminal.Config{}, ""); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("queued create=%v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("cancelled create waited for another operation")
	}
	if _, _, err := m.Prepare(ctx, 1); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("queued prepare=%v", err)
	}
}

func TestFailedCreateDoesNotEvict(t *testing.T) {
	m := newTestManager(t, Options{MaxSessions: 1})
	s, err := m.Create(context.Background(), terminal.Config{Shell: "cmd.exe"}, "")
	if err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(t.TempDir(), "missing")
	if _, err = m.Create(context.Background(), terminal.Config{Cwd: missing}, ""); err == nil {
		t.Fatal("accepted invalid cwd")
	}
	if list := m.List(); len(list) != 1 || list[0].ID != s.ID() {
		t.Fatalf("existing session removed: %+v", list)
	}
}

func TestDisabledSweeperStillAllowsManualSweep(t *testing.T) {
	var clock atomic.Int64
	clock.Store(time.Now().UnixNano())
	now := func() time.Time { return time.Unix(0, clock.Load()) }
	interval := time.Duration(0)
	m := newTestManager(t, Options{SweepInterval: &interval, IdleKill: time.Second, Now: now})
	command := `exit /b 0`
	s, err := m.Create(context.Background(), terminal.Config{Shell: "cmd.exe", Command: &command}, "")
	if err != nil {
		t.Fatal(err)
	}
	term, _ := s.View()
	waitExit(t, term)
	time.Sleep(50 * time.Millisecond)
	clock.Add(int64(2 * time.Second))
	if len(m.List()) != 1 {
		t.Fatal("disabled sweeper retired session")
	}
	if err := m.Sweep(); err != nil {
		t.Fatal(err)
	}
	if len(m.List()) != 0 || len(m.Tombstones()) != 1 {
		t.Fatalf("manual sweep: %+v", m.List())
	}
}
func TestPrepareLiveSessionWhileCreateBusy(t *testing.T) {
	m := newTestManager(t, Options{})
	s, err := m.Create(context.Background(), terminal.Config{Shell: "cmd.exe"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = m.acquireCreate(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer func() { m.createGate <- struct{}{} }()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	got, reason, err := m.Prepare(ctx, s.ID())
	if err != nil || got != s || reason != nil {
		t.Fatalf("active prepare blocked: got=%v reason=%v err=%v", got, reason, err)
	}
}
func TestObserveSessionLifecycle(t *testing.T) {
	m := newTestManager(t, Options{MaxSessions: 1})
	ctx := context.Background()
	s, err := m.Create(ctx, terminal.Config{Shell: "cmd.exe"}, "first")
	if err != nil {
		t.Fatal(err)
	}
	seen, old, known, changed, err := m.Observe(s.ID())
	if err != nil || !known || seen != s || old == nil {
		t.Fatalf("initial observe: %v %v %v", known, seen, err)
	}
	if err = s.HardReset(ctx, ResetOverrides{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-changed:
	default:
		t.Fatal("hard reset did not notify observers")
	}
	_, fresh, known, changed, err := m.Observe(s.ID())
	if err != nil || !known || fresh == nil || fresh == old {
		t.Fatal("hard reset did not replace observed terminal")
	}
	second, err := m.Create(ctx, terminal.Config{Shell: "cmd.exe"}, "second")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-changed:
	default:
		t.Fatal("eviction did not notify observers")
	}
	_, term, known, changed, err := m.Observe(s.ID())
	if err != nil || !known || term != nil {
		t.Fatal("evicted id was not retained as tombstone")
	}
	revived, tomb, err := m.Prepare(ctx, s.ID())
	if err != nil || tomb == nil || revived.ID() != s.ID() {
		t.Fatalf("revive: %v %v", tomb, err)
	}
	select {
	case <-changed:
	default:
		t.Fatal("revival did not notify observers")
	}
	_, term, known, changed, err = m.Observe(s.ID())
	if err != nil || !known || term == nil {
		t.Fatal("revived session not observed")
	}
	if err = m.Destroy(s.ID()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-changed:
	default:
		t.Fatal("destroy did not notify observers")
	}
	_, _, known, changed, err = m.Observe(s.ID())
	if err != nil || known {
		t.Fatal("destroyed id still known")
	}
	if err = m.Destroy(second.ID()); err != nil {
		t.Fatal(err)
	}
	_, _, _, changed, err = m.Observe(s.ID())
	if err != nil {
		t.Fatal(err)
	}
	if err = m.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-changed:
	default:
		t.Fatal("shutdown did not notify observers")
	}
	if _, _, _, _, err = m.Observe(s.ID()); !errors.Is(err, ErrManagerClosed) {
		t.Fatalf("closed manager: %v", err)
	}
}
