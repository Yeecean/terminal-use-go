package attach

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Microsoft/go-winio"
	"terminal-use-go/internal/session"
	"terminal-use-go/internal/terminal"
	"tuios.dev/vt"
)

func dialTestPipe(t *testing.T, path string) net.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := winio.DialPipeContext(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}
func pipeUntil(t *testing.T, conn net.Conn, want string) string {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	var all strings.Builder
	for {
		frame, err := ReadFrame(conn)
		if err != nil {
			t.Fatalf("waiting for %q: %v (received %q)", want, err, all.String())
		}
		if frame.Type != Data {
			t.Fatalf("unexpected frame %v", frame.Type)
		}
		all.Write(frame.Payload)
		if strings.Contains(all.String(), want) {
			_ = conn.SetReadDeadline(time.Time{})
			return all.String()
		}
	}
}
func waitTestScreen(t *testing.T, term *terminal.Terminal, want string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		for _, line := range term.Screen() {
			if strings.TrimSpace(line) == want {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("screen missing %q", want)
}
func waitScreenContains(t *testing.T, term *terminal.Terminal, want string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		for _, line := range term.Screen() {
			if strings.Contains(line, want) {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("screen missing %q", want)
}
func TestPipeReplayInteractionAndReplacement(t *testing.T) {
	m, err := session.New(session.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	sess, err := m.Create(context.Background(), terminal.Config{Shell: "cmd.exe", Cols: 80, Rows: 24}, "pipe")
	if err != nil {
		t.Fatal(err)
	}
	term, err := sess.View()
	if err != nil {
		t.Fatal(err)
	}
	waitScreenContains(t, term, ">")
	if err = sess.Use(context.Background(), func(t *terminal.Terminal) error {
		return t.TypeText(context.Background(), "set P2P=P2\nset P2Q=PRIOR\nset P2R=MARK\necho %P2P%-%P2Q%-%P2R%\n")
	}); err != nil {
		t.Fatal(err)
	}
	waitTestScreen(t, term, "P2-PRIOR-MARK")
	hub := NewHub(m)
	defer hub.Close()
	path, err := hub.Start(sess.ID())
	if err != nil {
		t.Fatal(err)
	}
	first := dialTestPipe(t, path)
	second := dialTestPipe(t, path)
	pipeUntil(t, first, "P2-PRIOR-MARK")
	pipeUntil(t, second, "P2-PRIOR-MARK")
	if err = WriteFrame(first, Data, []byte("echo %P2P%-PIPE-INPUT\r")); err != nil {
		t.Fatal(err)
	}
	pipeUntil(t, second, "P2-PIPE-INPUT")
	waitTestScreen(t, term, "P2-PIPE-INPUT")
	if err = WriteFrame(first, Resize, []byte("90,20")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		c, r := term.Size()
		if c == 90 && r == 20 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("resize not applied: %dx%d", c, r)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err = sess.HardReset(context.Background(), session.ResetOverrides{}); err != nil {
		t.Fatal(err)
	}
	fresh, err := sess.View()
	if err != nil {
		t.Fatal(err)
	}
	if fresh == term {
		t.Fatal("hard reset did not replace instance")
	}
	waitScreenContains(t, fresh, ">")
	if c, r := fresh.Size(); c != 90 || r != 20 {
		t.Fatalf("new size=%dx%d", c, r)
	}
	if err = WriteFrame(first, Data, []byte("set P2P=P2\recho %P2P%-PIPE-AFTER\r")); err != nil {
		t.Fatal(err)
	}
	pipeUntil(t, second, "P2-PIPE-AFTER")
	waitTestScreen(t, fresh, "P2-PIPE-AFTER")
	if err = WriteFrame(first, Detach, nil); err != nil {
		t.Fatal(err)
	}
	_ = first.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		_, e := ReadFrame(first)
		if e != nil {
			break
		}
	}
	if err = WriteFrame(second, Data, []byte("echo %P2P%-PIPE-STILL\r")); err != nil {
		t.Fatal(err)
	}
	pipeUntil(t, second, "P2-PIPE-STILL")
	bad := dialTestPipe(t, path)
	_, _ = pipeUntil(t, bad, "P2-PIPE-STILL"), bad
	if _, err = bad.Write([]byte{0x77, 0, 0, 0, 0}); err != nil {
		t.Fatal(err)
	}
	_ = bad.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		_, e := ReadFrame(bad)
		if e != nil {
			if ne, ok := e.(net.Error); ok && ne.Timeout() {
				t.Fatal("invalid frame connection remained open")
			}
			break
		}
	}
	partial := dialTestPipe(t, path)
	if _, err = partial.Write([]byte{Data, 0}); err != nil {
		t.Fatal(err)
	}
	_ = partial.Close()
	if err = WriteFrame(second, Data, []byte("exit\r")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-fresh.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("shell did not exit")
	}
	revived, tomb, err := m.Prepare(context.Background(), sess.ID())
	if err != nil || tomb == nil || tomb.Reason != "shell-exit" {
		t.Fatalf("shell revival: %v %v", tomb, err)
	}
	sess = revived
	fresh, err = sess.View()
	if err != nil {
		t.Fatal(err)
	}
	waitScreenContains(t, fresh, ">")
	if err = WriteFrame(second, Data, []byte("set P2P=P2\recho %P2P%-PIPE-REVIVED\r")); err != nil {
		t.Fatal(err)
	}
	pipeUntil(t, second, "P2-PIPE-REVIVED")
	waitTestScreen(t, fresh, "P2-PIPE-REVIVED")
	if err = m.Destroy(sess.ID()); err != nil {
		t.Fatal(err)
	}
	_ = second.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		_, e := ReadFrame(second)
		if e != nil {
			if errors.Is(e, io.EOF) || errors.Is(e, net.ErrClosed) || strings.Contains(strings.ToLower(e.Error()), "pipe") {
				break
			}
			t.Fatalf("destroy did not close pipe: %v", e)
		}
	}
}
func TestPipeSnapshotBoundaryAndSlowClient(t *testing.T) {
	m, err := session.New(session.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	sess, err := m.Create(context.Background(), terminal.Config{Cols: 100, Rows: 30}, "stream")
	if err != nil {
		t.Fatal(err)
	}
	term, err := sess.View()
	if err != nil {
		t.Fatal(err)
	}
	waitScreenContains(t, term, "PS ")
	hub := NewHub(m)
	defer hub.Close()
	path, err := hub.Start(sess.ID())
	if err != nil {
		t.Fatal(err)
	}
	command := `1..50 | ForEach-Object { Write-Output ('P2WIRE-' + $_.ToString('00')); Start-Sleep -Milliseconds 20 }` + "\n"
	if err = sess.Use(context.Background(), func(t *terminal.Terminal) error { return t.TypeText(context.Background(), command) }); err != nil {
		t.Fatal(err)
	}
	waitTestScreen(t, term, "P2WIRE-05")
	fast := dialTestPipe(t, path)
	_ = fast.SetReadDeadline(time.Now().Add(15 * time.Second))
	first, err := ReadFrame(fast)
	if err != nil || first.Type != Data {
		t.Fatalf("snapshot frame: %v", err)
	}
	view := vt.NewEmulator(100, 30)
	view.SetScrollbackMaxLines(1000)
	if _, err = view.Write(first.Payload); err != nil {
		t.Fatal(err)
	}
	capture := &terminal.Terminal{}
	_ = capture
	var replayText strings.Builder
	replayText.Write(first.Payload)
	for !strings.Contains(replayText.String(), "P2WIRE-50") {
		f, e := ReadFrame(fast)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = view.Write(f.Payload); e != nil {
			t.Fatal(e)
		}
		replayText.Write(f.Payload)
	}
	for i := 1; i <= 50; i++ {
		mark := fmt.Sprintf("P2WIRE-%02d", i)
		count := 0
		for row := 0; row < view.ScrollbackLen(); row++ {
			if strings.Contains(view.ScrollbackLine(row).String(), mark) {
				count++
			}
		}
		for row := 0; row < view.Height(); row++ {
			var line strings.Builder
			for col := 0; col < view.Width(); col++ {
				cell := view.CellAt(col, row)
				if cell != nil {
					line.WriteString(cell.Content)
				}
			}
			if strings.Contains(line.String(), mark) {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("%s visible %d times across snapshot boundary", mark, count)
		}
	}
	_ = fast.SetReadDeadline(time.Time{})
	slow := dialTestPipe(t, path)
	// Leave slow unread while the fast client drains a large output stream.
	got := make(chan error, 1)
	go func() {
		_ = fast.SetReadDeadline(time.Now().Add(20 * time.Second))
		var b strings.Builder
		for {
			f, e := ReadFrame(fast)
			if e != nil {
				got <- e
				return
			}
			b.Write(f.Payload)
			if strings.Contains(b.String(), "P2-SLOW-END-42") {
				got <- nil
				return
			}
		}
	}()
	command = `[Console]::Write(('x' * 1500000)); Write-Output ('P2-SLOW-END-' + 42)` + "\n"
	if err = sess.Use(context.Background(), func(t *terminal.Terminal) error { return t.TypeText(context.Background(), command) }); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-got:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(22 * time.Second):
		t.Fatal("fast client stalled")
	}
	deadline := time.Now().Add(10 * time.Second)
	for len(hub.slots) > 1 && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
	}
	if len(hub.slots) != 1 {
		t.Fatalf("slow client not disconnected: %d active", len(hub.slots))
	}
	_ = slow.Close()
}
func TestPipeSurvivesTombstoneUntilExpiry(t *testing.T) {
	var clock atomic.Int64
	base := time.Now()
	clock.Store(base.UnixNano())
	interval := time.Duration(0)
	m, err := session.New(session.Options{IdleKill: time.Second, TombstoneRetention: time.Second, SweepInterval: &interval, Now: func() time.Time { return time.Unix(0, clock.Load()) }})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	sess, err := m.Create(context.Background(), terminal.Config{Shell: "cmd.exe"}, "")
	if err != nil {
		t.Fatal(err)
	}
	hub := NewHub(m)
	defer hub.Close()
	path, err := hub.Start(sess.ID())
	if err != nil {
		t.Fatal(err)
	}
	clock.Store(base.Add(2 * time.Second).UnixNano())
	if err = m.Sweep(); err != nil {
		t.Fatal(err)
	}
	_, term, known, _, err := m.Observe(sess.ID())
	if err != nil || !known || term != nil {
		t.Fatal("missing idle tombstone")
	}
	conn := dialTestPipe(t, path)
	clock.Store(base.Add(4 * time.Second).UnixNano())
	if err = m.Sweep(); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, err = ReadFrame(conn)
	if err == nil {
		t.Fatal("expired tombstone kept pipe open")
	}
	if e, ok := err.(net.Error); ok && e.Timeout() {
		t.Fatal("expired tombstone listener did not close")
	}
}
