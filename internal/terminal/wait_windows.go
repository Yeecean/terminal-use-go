package terminal

import (
	"context"
	"errors"
	"time"
)

type WaitOutcome struct {
	Matched  bool
	Exited   bool
	Quiet    bool
	Fallback bool
	Result   Result
}

// WaitQuiet observes actual output since the request began. If the process
// finishes first, Exited and Result describe its drained final state.
func (t *Terminal) WaitQuiet(ctx context.Context, quiet time.Duration) (WaitOutcome, error) {
	return t.waitQuiet(ctx, quiet, false)
}

// WaitCommand waits for Command Session exit. On an interactive Windows shell,
// it uses at least two seconds of silence and reports Fallback.
func (t *Terminal) WaitCommand(ctx context.Context, quiet time.Duration) (WaitOutcome, error) {
	if ctx == nil {
		return WaitOutcome{}, errors.New("context is required")
	}
	if quiet < 0 || quiet > 10*time.Second {
		return WaitOutcome{}, errors.New("quiet period must be between 0 and 10s")
	}
	if t.isCommand {
		result, err := t.Wait(ctx)
		return WaitOutcome{Exited: err == nil, Result: result}, err
	}
	if quiet < 2*time.Second {
		quiet = 2 * time.Second
	}
	return t.waitQuiet(ctx, quiet, true)
}

func (t *Terminal) waitQuiet(ctx context.Context, quiet time.Duration, fallback bool) (WaitOutcome, error) {
	if ctx == nil {
		return WaitOutcome{}, errors.New("context is required")
	}
	if quiet < 0 || quiet > 10*time.Second {
		return WaitOutcome{}, errors.New("quiet period must be between 0 and 10s")
	}
	started := time.Now()
	for {
		if err := ctx.Err(); err != nil {
			return WaitOutcome{}, err
		}
		select {
		case <-t.done:
			result, _ := t.Wait(context.Background())
			return WaitOutcome{Exited: true, Result: result}, nil
		default:
		}
		t.mu.Lock()
		last, activity := t.lastOutput, t.activity
		t.mu.Unlock()
		if last.Before(started) {
			last = started
		}
		remaining := time.Until(last.Add(quiet))
		if remaining <= 0 {
			return WaitOutcome{Quiet: true, Fallback: fallback}, nil
		}
		timer := time.NewTimer(remaining)
		select {
		case <-ctx.Done():
			timer.Stop()
			return WaitOutcome{}, ctx.Err()
		case <-t.done:
			timer.Stop()
		case <-activity:
			timer.Stop()
		case <-timer.C:
		}
	}
}
