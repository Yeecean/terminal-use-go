package terminal

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func durationPtr(d time.Duration) *time.Duration { return &d }

func readyForSettle(t *testing.T) *Terminal {
	t.Helper()
	term, err := Start(Config{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = term.Close() })
	if err = term.TypeText(context.Background(), "function prompt {'P1-SETTLE> '}\n"); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, term, "P1-SETTLE>")
	return term
}

func TestPerformSettleCountsBatches(t *testing.T) {
	term := readyForSettle(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	options := SettleOptions{Idle: durationPtr(500 * time.Millisecond), MaxWait: durationPtr(3 * time.Second)}
	start := time.Now()
	result, err := term.Perform(ctx, options, func(ctx context.Context) error {
		return term.TypeText(ctx, "Write-Output ('p1-settle-' + 1); Start-Sleep -Milliseconds 300; Write-Output ('p1-settle-' + 2)\n")
	})
	if err != nil || result.TimedOut || result.Received == 0 || time.Since(start) < 650*time.Millisecond {
		t.Fatalf("settle=%+v elapsed=%v err=%v", result, time.Since(start), err)
	}
	waitScreen(t, term, "p1-settle-2")
}

func TestPerformNoOutputAndContinuousTimeout(t *testing.T) {
	term := readyForSettle(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if _, err := term.WaitQuiet(ctx, 300*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	noOutput, err := term.Perform(ctx, SettleOptions{Idle: durationPtr(50 * time.Millisecond), MaxWait: durationPtr(500 * time.Millisecond)}, func(context.Context) error { return nil })
	if err != nil || noOutput.TimedOut || noOutput.Received != 0 || noOutput.Elapsed < 450*time.Millisecond {
		t.Fatalf("no output=%+v err=%v", noOutput, err)
	}
	busy, err := term.Perform(ctx, SettleOptions{Idle: durationPtr(500 * time.Millisecond), MaxWait: durationPtr(1200 * time.Millisecond)}, func(ctx context.Context) error {
		return term.TypeText(ctx, "for ($i=1; $i -le 50; $i++) { Write-Output ('p1-settle-live-' + $i); Start-Sleep -Milliseconds 40 }\n")
	})
	if err != nil || !busy.TimedOut || busy.Received == 0 {
		t.Fatalf("continuous=%+v err=%v", busy, err)
	}
	if !strings.Contains(strings.Join(term.Screen(), "\n"), "p1-settle-live-") {
		t.Fatal("output not readable while waiting")
	}
}

func TestPerformCancellationAndBounds(t *testing.T) {
	term := readyForSettle(t)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := term.Perform(ctx, SettleOptions{}, func(context.Context) error { return nil }); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cancel=%v", err)
	}
	if _, err := term.Perform(context.Background(), SettleOptions{Idle: durationPtr(-time.Second)}, func(context.Context) error { return nil }); err == nil {
		t.Fatal("accepted negative idle")
	}
	result, err := term.Perform(context.Background(), SettleOptions{Idle: durationPtr(0), MaxWait: durationPtr(11 * time.Second)}, func(context.Context) error { return nil })
	if err != nil || !result.Capped {
		t.Fatalf("cap=%+v err=%v", result, err)
	}
	if err = term.TypeText(context.Background(), "Write-Output ('p1-after-settle-' + 42)\n"); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, term, "p1-after-settle-42")
}
