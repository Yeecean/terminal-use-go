package terminal

import (
	"context"
	"errors"
	"fmt"
	"io"

	"tuios.dev/vt/snapshot"
)

const MaxQueuedOutput = 1024 * 1024

var ErrSlowSubscriber = errors.New("terminal output subscriber exceeded queue limit")
var ErrSubscriptionClosed = errors.New("terminal output subscription closed")
var ErrTargetChanged = errors.New("session lifecycle changed")

type OutputSubscription struct {
	terminal *Terminal
	queue    [][]byte
	bytes    int
	wake     chan struct{}
	err      error
}

// SubscribeOutput captures a snapshot and registers for later PTY bytes under
// one VT lock; replay encoding and consumer I/O happen outside that lock.
func (t *Terminal) SubscribeOutput(history int) (*snapshot.State, *OutputSubscription, error) {
	if history < 0 || history > 50000 {
		return nil, nil, fmt.Errorf("snapshot history must be 0–50000")
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if snapshotTooLarge(t.emu.Width(), t.emu.Height(), min(history, t.emu.ScrollbackLen())) {
		return nil, nil, fmt.Errorf("snapshot exceeds 1000000 cells")
	}
	captureHistory := history
	if captureHistory == 0 {
		captureHistory = -1
	}
	state := snapshot.Capture(t.emu, t.emu.Width(), t.emu.Height(), captureHistory, 0)
	sub := &OutputSubscription{terminal: t, wake: make(chan struct{}, 1)}
	if t.subscribers == nil {
		t.subscribers = make(map[*OutputSubscription]struct{})
	}
	t.subscribers[sub] = struct{}{}
	return state, sub, nil
}
func (t *Terminal) publishOutputLocked(data []byte) {
	for sub := range t.subscribers {
		if len(data) > MaxQueuedOutput-sub.bytes {
			sub.err = ErrSlowSubscriber
			sub.queue = nil
			sub.bytes = 0
			delete(t.subscribers, sub)
		} else {
			sub.queue = append(sub.queue, append([]byte(nil), data...))
			sub.bytes += len(data)
		}
		select {
		case sub.wake <- struct{}{}:
		default:
		}
	}
}
func (s *OutputSubscription) Next(ctx context.Context) ([]byte, error) { return s.NextUntil(ctx, nil) }

// NextUntil also stops when the observed session lifecycle changes.
func (s *OutputSubscription) NextUntil(ctx context.Context, changed <-chan struct{}) ([]byte, error) {
	if ctx == nil {
		return nil, errors.New("context is required")
	}
	for {
		select {
		case <-changed:
			return nil, ErrTargetChanged
		default:
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		t := s.terminal
		t.mu.Lock()
		if s.err != nil {
			err := s.err
			t.mu.Unlock()
			return nil, err
		}
		if len(s.queue) > 0 {
			data := s.queue[0]
			s.queue[0] = nil
			s.queue = s.queue[1:]
			s.bytes -= len(data)
			t.mu.Unlock()
			return data, nil
		}
		t.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-t.done:
			t.mu.Lock()
			empty := len(s.queue) == 0
			err := s.err
			t.mu.Unlock()
			if err != nil {
				return nil, err
			}
			if empty {
				return nil, io.EOF
			}
		case <-changed:
			return nil, ErrTargetChanged
		case <-s.wake:
		}
	}
}
func (s *OutputSubscription) Close() {
	t := s.terminal
	t.mu.Lock()
	defer t.mu.Unlock()
	if s.err == nil {
		s.err = ErrSubscriptionClosed
	}
	s.queue = nil
	s.bytes = 0
	delete(t.subscribers, s)
	select {
	case s.wake <- struct{}{}:
	default:
	}
}
