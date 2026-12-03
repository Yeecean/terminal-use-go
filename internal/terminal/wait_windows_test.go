package terminal

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestWaitQuietRestartsOnOutput(t *testing.T) {
	term, err := Start(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	if err = term.Write(context.Background(), []byte("Write-Output ('p1-batch-' + 1); Start-Sleep -Milliseconds 400; Write-Output ('p1-batch-' + 2)\r")); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, term, "p1-batch-1")
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	outcome, err := term.WaitQuiet(ctx, 500*time.Millisecond)
	elapsed := time.Since(start)
	if err != nil || !outcome.Quiet || outcome.Exited || elapsed < 700*time.Millisecond {
		t.Fatalf("outcome=%+v elapsed=%v err=%v", outcome, elapsed, err)
	}
	waitScreen(t, term, "p1-batch-2")
}

func TestWaitCommandAndCancellation(t *testing.T) {
	cmd := `Start-Sleep -Milliseconds 300; Write-Output ('p1-command-' + 42); cmd.exe /d /c exit 3`
	term, err := Start(Config{Command: &cmd})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err = term.WaitCommand(ctx, 0); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout=%v", err)
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel2()
	outcome, err := term.WaitCommand(ctx2, 0)
	if err != nil || !outcome.Exited || outcome.Result.ExitCode != 3 || outcome.Result.Err != nil {
		t.Fatalf("outcome=%+v err=%v", outcome, err)
	}
	waitScreen(t, term, "p1-command-42")
}

func TestWaitShellFallbackAndZero(t *testing.T) {
	term, err := Start(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	zero, err := term.WaitQuiet(context.Background(), 0)
	if err != nil || !zero.Quiet {
		t.Fatalf("zero=%+v err=%v", zero, err)
	}
	if _, err = term.WaitQuiet(context.Background(), -1); err == nil {
		t.Fatal("accepted negative quiet period")
	}
	if _, err = term.WaitQuiet(context.Background(), 11*time.Second); err == nil {
		t.Fatal("accepted excessive quiet period")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	started := time.Now()
	outcome, err := term.WaitCommand(ctx, 0)
	if err != nil || !outcome.Quiet || !outcome.Fallback || time.Since(started) < 2*time.Second {
		t.Fatalf("fallback=%+v elapsed=%v err=%v", outcome, time.Since(started), err)
	}
}
func TestWaitQuietTimesOutWhileOutputContinues(t *testing.T) {
	term, err := Start(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	cmd := "1..30 | ForEach-Object { Write-Output ('p1-live-' + $_); Start-Sleep -Milliseconds 100 }\r"
	if err = term.Write(context.Background(), []byte(cmd)); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, term, "p1-live-1")
	ctx, cancel := context.WithTimeout(context.Background(), 650*time.Millisecond)
	defer cancel()
	if _, err := term.WaitQuiet(ctx, 300*time.Millisecond); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("continuous output wait=%v", err)
	}
	if len(term.Screen()) == 0 {
		t.Fatal("session unreadable after timeout")
	}
}
func TestShellCommandFallbackCanPrecedeCommandOutput(t *testing.T) {
	term := readyForSettle(t)
	command := "Start-Sleep -Milliseconds 5000; Write-Output ('p1-slow-' + 42)\n"
	if err := term.TypeText(context.Background(), command); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	outcome, err := term.WaitCommand(ctx, 0)
	if err != nil || !outcome.Quiet || !outcome.Fallback || outcome.Exited {
		t.Fatalf("fallback=%+v err=%v", outcome, err)
	}
	for _, line := range term.Screen() {
		if strings.TrimSpace(line) == "p1-slow-42" {
			t.Fatal("command completed before fallback")
		}
	}
	waitScreen(t, term, "p1-slow-42")
}
