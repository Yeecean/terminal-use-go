package terminal

import (
	"context"
	"errors"
	"time"
)

type SettleOptions struct{ Idle, MaxWait *time.Duration }
type SettleResult struct {
	Received                 uint64
	Elapsed                  time.Duration
	TimedOut, Capped, Exited bool
}

// Perform starts observing output before action sends input, then waits for a
// quiet period. Each request is independent and never owns the process.
func (t *Terminal) Perform(ctx context.Context, options SettleOptions, action func(context.Context) error) (SettleResult, error) {
	if ctx == nil || action == nil {
		return SettleResult{}, errors.New("context and action are required")
	}
	idle, maxWait := 200*time.Millisecond, 5*time.Second
	if options.Idle != nil {
		idle = *options.Idle
	}
	if options.MaxWait != nil {
		maxWait = *options.MaxWait
	}
	if idle < 0 || idle > 10*time.Second || maxWait < 0 {
		return SettleResult{}, errors.New("invalid settle durations")
	}
	capped := maxWait > 10*time.Second
	if capped {
		maxWait = 10 * time.Second
	}
	if err := ctx.Err(); err != nil {
		return SettleResult{}, err
	}
	started := time.Now()
	t.mu.Lock()
	base := t.outputBytes
	t.mu.Unlock()
	if err := action(ctx); err != nil {
		return SettleResult{}, err
	}
	noActivity := min(maxWait, max(idle*4, time.Second))
	deadline := started.Add(maxWait)
	for {
		if err := ctx.Err(); err != nil {
			return SettleResult{}, err
		}
		t.mu.Lock()
		count, last, activity := t.outputBytes-base, t.lastOutput, t.activity
		t.mu.Unlock()
		result := SettleResult{Received: count, Elapsed: time.Since(started), Capped: capped}
		select {
		case <-t.done:
			t.mu.Lock()
			result.Received = t.outputBytes - base
			t.mu.Unlock()
			result.Elapsed = time.Since(started)
			result.Exited = true
			return result, nil
		default:
		}
		quietAt := started.Add(noActivity)
		if count > 0 {
			quietAt = last.Add(idle)
		}
		now := time.Now()
		if !now.Before(deadline) {
			result.TimedOut = count > 0
			return result, nil
		}
		if !now.Before(quietAt) {
			return result, nil
		}
		timer := time.NewTimer(time.Until(minTime(deadline, quietAt)))
		select {
		case <-ctx.Done():
			timer.Stop()
			return SettleResult{}, ctx.Err()
		case <-t.done:
			timer.Stop()
		case <-activity:
			timer.Stop()
		case <-timer.C:
		}
	}
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
