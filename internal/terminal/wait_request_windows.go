package terminal

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

type WaitRequest struct {
	Until     string
	Pattern   *string
	TimeoutMS *int
	QuietMS   *int
}

type WaitResult struct {
	WaitOutcome
	Screen   ReadWindow
	TimedOut bool
	Elapsed  time.Duration
}

// WaitFor applies the upstream timeout and quiet defaults to a single request.
func (t *Terminal) WaitFor(ctx context.Context, request WaitRequest) (WaitResult, error) {
	if ctx == nil {
		return WaitResult{}, errors.New("context is required")
	}
	if err := ctx.Err(); err != nil {
		return WaitResult{}, err
	}
	mode := request.Until
	if mode == "" {
		mode = "command"
	}
	if mode != "command" && mode != "quiet" {
		return WaitResult{}, fmt.Errorf("invalid wait mode %q", mode)
	}
	timeout := 30000
	if request.TimeoutMS != nil {
		timeout = *request.TimeoutMS
	}
	if timeout < 0 || timeout > 600000 {
		return WaitResult{}, errors.New("timeout must be between 0 and 600000 ms")
	}
	quiet := 300
	if mode == "quiet" {
		quiet = 1000
	}
	if request.QuietMS != nil {
		quiet = *request.QuietMS
	}
	if quiet < 0 || quiet > 10000 {
		return WaitResult{}, errors.New("quiet period must be between 0 and 10000 ms")
	}
	var pattern *patternMatcher
	var err error
	if request.Pattern != nil {
		pattern, err = compilePattern(*request.Pattern)
		if err != nil {
			return WaitResult{}, err
		}
	}
	started := time.Now()
	var outcome WaitOutcome
	timedOut := false
	if timeout == 0 {
		if pattern != nil {
			t.mu.Lock()
			rows := min(1000, t.emu.Height()+200)
			t.mu.Unlock()
			window, readErr := t.readWindow(rows, 0, true, false)
			if readErr != nil {
				return WaitResult{}, readErr
			}
			outcome.Matched, err = pattern.MatchString(strings.Join(window.Text, "\n"))
			if err != nil {
				return WaitResult{}, fmt.Errorf("match pattern: %w", err)
			}
		} else if mode == "quiet" && quiet == 0 {
			outcome.Quiet = true
		}
		if !outcome.Matched && !outcome.Quiet {
			select {
			case <-t.done:
				outcome.Result, _ = t.Wait(context.Background())
				outcome.Exited = true
			default:
				timedOut = true
			}
		}
	} else {
		deadlineCtx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Millisecond)
		if pattern != nil {
			outcome, err = t.waitPattern(deadlineCtx, pattern)
		} else if mode == "quiet" {
			outcome, err = t.WaitQuiet(deadlineCtx, time.Duration(quiet)*time.Millisecond)
		} else {
			outcome, err = t.WaitCommand(deadlineCtx, time.Duration(quiet)*time.Millisecond)
		}
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return WaitResult{}, ctx.Err()
			}
			if errors.Is(err, context.DeadlineExceeded) {
				timedOut = true
			} else {
				return WaitResult{}, err
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return WaitResult{}, err
	}
	screen, err := t.Read(0, 0, true)
	if err != nil {
		return WaitResult{}, err
	}
	return WaitResult{WaitOutcome: outcome, Screen: screen, TimedOut: timedOut, Elapsed: time.Since(started)}, nil
}
