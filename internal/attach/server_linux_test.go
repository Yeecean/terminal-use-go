package attach

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"terminal-use-go/internal/session"
	"terminal-use-go/internal/terminal"
)

func TestUnixSocketReplayInteractionResetAndCleanup(t *testing.T) {
	setupAttachRuntime(t)
	manager, err := session.New(session.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	sess, err := manager.Create(context.Background(), terminal.Config{Shell: "/bin/sh", Cols: 80, Rows: 24}, "socket")
	if err != nil {
		t.Fatal(err)
	}
	term, err := sess.View()
	if err != nil {
		t.Fatal(err)
	}
	if err = sess.Use(context.Background(), func(current *terminal.Terminal) error {
		return current.TypeText(context.Background(), "export TU_ATTACH_VALUE=kept; printf 'ATTACH-%s\\n' \"$TU_ATTACH_VALUE\"\n")
	}); err != nil {
		t.Fatal(err)
	}
	waitScreenFor(t, term, "ATTACH-kept")

	hub := NewHub(manager)
	defer hub.Close()
	path, err := hub.Start(sess.ID())
	if err != nil {
		t.Fatal(err)
	}
	first := dialUnixForTest(t, path)
	second := dialUnixForTest(t, path)
	readFramesFor(t, first, "ATTACH-kept")
	readFramesFor(t, second, "ATTACH-kept")

	if err = WriteFrame(first, Data, []byte("printf 'FIRST-%s\\n' \"$TU_ATTACH_VALUE\"\n")); err != nil {
		t.Fatal(err)
	}
	readFramesFor(t, first, "FIRST-kept")
	readFramesFor(t, second, "FIRST-kept")
	waitScreenFor(t, term, "FIRST-kept")

	if err = WriteFrame(first, Resize, []byte("90,20")); err != nil {
		t.Fatal(err)
	}
	waitSizeFor(t, term, 90, 20)
	if err = sess.HardReset(context.Background(), session.ResetOverrides{}); err != nil {
		t.Fatal(err)
	}
	fresh, err := sess.View()
	if err != nil {
		t.Fatal(err)
	}
	if fresh == term {
		t.Fatal("hard reset did not replace the terminal")
	}
	waitSizeFor(t, fresh, 90, 20)
	if err = WriteFrame(first, Data, []byte("printf 'RESET-%s\\n' POST\n")); err != nil {
		t.Fatal(err)
	}
	readFramesFor(t, first, "RESET-POST")
	readFramesFor(t, second, "RESET-POST")
	waitScreenFor(t, fresh, "RESET-POST")

	if err = WriteFrame(first, Detach, nil); err != nil {
		t.Fatal(err)
	}
	_ = first.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		_, err = ReadFrame(first)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				t.Fatal("detached connection remained open")
			}
			break
		}
	}
	_ = first.Close()
	if err = WriteFrame(second, Data, []byte("printf 'STILL-%s\\n' LIVE\n")); err != nil {
		t.Fatal(err)
	}
	readFramesFor(t, second, "STILL-LIVE")

	if err = manager.Destroy(sess.ID()); err != nil {
		t.Fatal(err)
	}
	_ = second.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		_, err = ReadFrame(second)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				t.Fatal("destroy did not close the attach connection")
			}
			if !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) && !strings.Contains(strings.ToLower(err.Error()), "closed") {
				t.Fatalf("unexpected close error: %v", err)
			}
			break
		}
	}
	_ = second.Close()
	waitPathRemoved(t, path)
}

func dialUnixForTest(t *testing.T, path string) net.Conn {
	t.Helper()
	conn, err := net.DialTimeout("unix", path, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func readFramesFor(t *testing.T, conn net.Conn, want string) string {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	var received strings.Builder
	for {
		frame, err := ReadFrame(conn)
		if err != nil {
			t.Fatalf("waiting for %q: %v (received %q)", want, err, received.String())
		}
		if frame.Type != Data {
			t.Fatalf("unexpected frame %d while waiting for %q", frame.Type, want)
		}
		received.Write(frame.Payload)
		if strings.Contains(received.String(), want) {
			_ = conn.SetReadDeadline(time.Time{})
			return received.String()
		}
	}
}

func waitScreenFor(t *testing.T, term *terminal.Terminal, want string) {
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
	t.Fatalf("screen missing %q:\n%s", want, strings.Join(term.Screen(), "\n"))
}

func waitSizeFor(t *testing.T, term *terminal.Terminal, wantCols, wantRows int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		cols, rows := term.Size()
		if cols == wantCols && rows == wantRows {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	cols, rows := term.Size()
	t.Fatalf("terminal size = %dx%d, want %dx%d", cols, rows, wantCols, wantRows)
}

func waitPathRemoved(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("socket path %s was not removed", path)
}
