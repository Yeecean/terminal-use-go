package attach

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"sync"
	"time"

	"terminal-use-go/internal/session"
	"terminal-use-go/internal/terminal"
	"tuios.dev/vt/snapshot"
)

const maxClients = 32

type Hub struct {
	manager *session.Manager
	mu      sync.RWMutex
	servers map[int]*pipeServer
	slots   chan struct{}
	closed  bool
	wg      sync.WaitGroup
}
type pipeServer struct {
	hub      *Hub
	id       int
	path     string
	listener net.Listener
	stopOnce sync.Once
	stopping chan struct{}
	done     chan struct{}
	mu       sync.Mutex
	clients  map[net.Conn]struct{}
	wg       sync.WaitGroup
}

func NewHub(manager *session.Manager) *Hub {
	return &Hub{manager: manager, servers: make(map[int]*pipeServer), slots: make(chan struct{}, maxClients)}
}

// Start creates the stable per-session listener. It follows a reserved ID even
// while that ID is tombstoned and reconnects it to a later terminal instance.
func (h *Hub) Start(id int) (string, error) {
	if h.manager == nil {
		return "", errors.New("session manager is required")
	}
	_, _, known, _, err := h.manager.Observe(id)
	if err != nil {
		return "", err
	}
	if !known {
		return "", session.ErrUnknown
	}
	path := PipePath(os.Getpid(), id)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return "", errors.New("attach hub closed")
	}
	if server := h.servers[id]; server != nil {
		return server.path, nil
	}
	listener, err := ListenLocal(path)
	if err != nil {
		return "", err
	}
	server := &pipeServer{hub: h, id: id, path: path, listener: listener, stopping: make(chan struct{}), done: make(chan struct{}), clients: make(map[net.Conn]struct{})}
	h.servers[id] = server
	h.wg.Add(1)
	go server.run()
	return path, nil
}

// Path returns the listener path recorded when the Hub started this session.
// It does not start, probe, or otherwise change any attach endpoint.
func (h *Hub) Path(id int) (string, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	server := h.servers[id]
	if server == nil {
		return "", false
	}
	return server.path, true
}
func (h *Hub) Remove(id int) {
	h.mu.Lock()
	server := h.servers[id]
	h.mu.Unlock()
	if server != nil {
		server.stop()
		<-server.done
	}
}
func (h *Hub) Close() {
	h.mu.Lock()
	h.closed = true
	servers := make([]*pipeServer, 0, len(h.servers))
	for _, server := range h.servers {
		servers = append(servers, server)
	}
	h.mu.Unlock()
	for _, server := range servers {
		server.stop()
	}
	h.wg.Wait()
}
func (s *pipeServer) stop() {
	s.stopOnce.Do(func() {
		close(s.stopping)
		_ = s.listener.Close()
		s.mu.Lock()
		for conn := range s.clients {
			_ = conn.Close()
		}
		s.mu.Unlock()
	})
}
func (s *pipeServer) run() {
	defer s.hub.wg.Done()
	defer close(s.done)
	defer func() {
		s.hub.mu.Lock()
		if s.hub.servers[s.id] == s {
			delete(s.hub.servers, s.id)
		}
		s.hub.mu.Unlock()
	}()
	s.wg.Add(1)
	go func() { defer s.wg.Done(); s.watch() }()
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			break
		}
		select {
		case s.hub.slots <- struct{}{}:
		default:
			_ = conn.Close()
			continue
		}
		s.mu.Lock()
		select {
		case <-s.stopping:
			s.mu.Unlock()
			<-s.hub.slots
			_ = conn.Close()
			continue
		default:
		}
		s.clients[conn] = struct{}{}
		s.wg.Add(1)
		s.mu.Unlock()
		go func() {
			defer s.wg.Done()
			defer func() { s.mu.Lock(); delete(s.clients, conn); s.mu.Unlock(); <-s.hub.slots }()
			s.serve(conn)
		}()
	}
	s.stop()
	s.wg.Wait()
}
func (s *pipeServer) watch() {
	for {
		_, _, known, changed, err := s.hub.manager.Observe(s.id)
		if err != nil || !known {
			s.stop()
			return
		}
		select {
		case <-changed:
		case <-s.stopping:
			return
		}
	}
}
func (s *pipeServer) serve(conn net.Conn) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer conn.Close()
	readDone := make(chan struct{})
	go func() { defer close(readDone); _ = s.readInput(ctx, conn); cancel(); _ = conn.Close() }()
	_ = s.writeOutput(ctx, conn)
	cancel()
	_ = conn.Close()
	<-readDone
}
func (s *pipeServer) readInput(ctx context.Context, conn net.Conn) error {
	for {
		frame, err := ReadFrame(conn)
		if err != nil {
			return err
		}
		if frame.Type == Detach {
			return nil
		}
		sess, term, known, _, err := s.hub.manager.Observe(s.id)
		if err != nil {
			return err
		}
		if !known {
			return session.ErrUnknown
		}
		if sess == nil || term == nil {
			continue
		}
		switch frame.Type {
		case Data:
			err = sess.Use(ctx, func(current *terminal.Terminal) error {
				if current != term {
					return terminal.ErrTargetChanged
				}
				return current.Write(ctx, frame.Payload)
			})
		case Resize:
			cols, rows, e := ParseResize(frame.Payload)
			if e != nil {
				return e
			}
			err = sess.Resize(ctx, cols, rows)
		}
		if err != nil && !errors.Is(err, terminal.ErrTargetChanged) && !errors.Is(err, terminal.ErrClosed) && !errors.Is(err, session.ErrUnknown) {
			return err
		}
	}
}
func (s *pipeServer) writeOutput(ctx context.Context, conn net.Conn) error {
	var previous *terminal.Terminal
	var sub *terminal.OutputSubscription
	defer func() {
		if sub != nil {
			sub.Close()
		}
	}()
	for {
		_, term, known, changed, err := s.hub.manager.Observe(s.id)
		if err != nil {
			return err
		}
		if !known {
			return session.ErrUnknown
		}
		if term != previous {
			if sub != nil {
				sub.Close()
				sub = nil
			}
			previous = term
			if term != nil {
				state, subscription, e := term.SubscribeOutput(1000)
				if e != nil {
					return e
				}
				sub = subscription
				_, current, stillKnown, _, e := s.hub.manager.Observe(s.id)
				if e != nil {
					return e
				}
				if !stillKnown {
					return session.ErrUnknown
				}
				if current != term {
					previous = nil
					continue
				}
				replay := snapshot.Replay(state)
				if replay == nil {
					return errors.New("failed to encode terminal snapshot")
				}
				if e = writeData(conn, replay); e != nil {
					return e
				}
			}
		}
		if term == nil {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-changed:
				continue
			}
		}
		data, e := sub.NextUntil(ctx, changed)
		if errors.Is(e, terminal.ErrTargetChanged) {
			continue
		}
		if errors.Is(e, io.EOF) {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-changed:
				continue
			}
		}
		if e != nil {
			return e
		}
		_, current, stillKnown, _, e := s.hub.manager.Observe(s.id)
		if e != nil {
			return e
		}
		if !stillKnown {
			return session.ErrUnknown
		}
		if current != term {
			continue
		}
		if e = writeData(conn, data); e != nil {
			return e
		}
	}
}
func writeData(conn net.Conn, data []byte) error {
	for len(data) > 0 {
		n := min(len(data), MaxPayload)
		if err := conn.SetWriteDeadline(time.Now().Add(writeTimeout)); err != nil {
			return err
		}
		if err := WriteFrame(conn, Data, data[:n]); err != nil {
			return err
		}
		data = data[n:]
	}
	return nil
}
