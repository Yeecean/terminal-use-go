package terminal

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"tuios.dev/vt"
	"tuios.dev/vt/snapshot"
)

func TestOutputSnapshotAndLiveBoundary(t *testing.T) {
	term := readyForSettle(t)
	command := `1..50 | ForEach-Object { Write-Output ('P2SEQ-' + $_.ToString('00')); Start-Sleep -Milliseconds 10 }` + "\n"
	if err := term.TypeText(context.Background(), command); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, term, "P2SEQ-05")
	state, sub, err := term.SubscribeOutput(1000)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	replay := vt.NewEmulator(state.Width, state.Height)
	replay.SetScrollbackMaxLines(1000)
	if _, err = replay.Write(snapshot.Replay(state)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	target := &Terminal{emu: replay}
	for {
		win, e := target.Read(1000, 0, true)
		if e != nil {
			t.Fatal(e)
		}
		if strings.Contains(strings.Join(win.Text, "\n"), "P2SEQ-50") {
			break
		}
		data, e := sub.Next(ctx)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = replay.Write(data); e != nil {
			t.Fatal(e)
		}
	}
	win, err := target.Read(1000, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Join(win.Text, "\n")
	for i := 1; i <= 50; i++ {
		marker := fmt.Sprintf("P2SEQ-%02d", i)
		if count := strings.Count(lines, marker); count != 1 {
			t.Fatalf("%s appears %d times in replay and live stream", marker, count)
		}
	}
}
func TestSlowOutputSubscriberIsIsolated(t *testing.T) {
	emu := vt.NewEmulator(4, 2)
	term := &Terminal{emu: emu, done: make(chan struct{})}
	_, slow, err := term.SubscribeOutput(0)
	if err != nil {
		t.Fatal(err)
	}
	defer slow.Close()
	_, fast, err := term.SubscribeOutput(0)
	if err != nil {
		t.Fatal(err)
	}
	defer fast.Close()
	block := make([]byte, MaxQueuedOutput/2)
	term.mu.Lock()
	term.publishOutputLocked(block)
	term.mu.Unlock()
	if _, err = fast.Next(context.Background()); err != nil {
		t.Fatal(err)
	}
	term.mu.Lock()
	term.publishOutputLocked(block)
	term.publishOutputLocked([]byte("x"))
	term.mu.Unlock()
	if _, err = slow.Next(context.Background()); !errors.Is(err, ErrSlowSubscriber) {
		t.Fatalf("slow subscriber error=%v", err)
	}
	first, err := fast.Next(context.Background())
	if err != nil || len(first) != len(block) {
		t.Fatalf("fast subscriber interrupted: %d %v", len(first), err)
	}
	last, err := fast.Next(context.Background())
	if err != nil || string(last) != "x" {
		t.Fatalf("fast subscriber lost data: %q %v", last, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = fast.Next(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation=%v", err)
	}
}
