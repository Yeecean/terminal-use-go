// One PTY plus one VT behind a single lock. Every touch of the emulator
// (output, resize, screen reads, screenshot, snapshot) happens under mu, so the
// pump goroutine and the checks never race. Blocking I/O stays outside the lock.
package main

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/x/xpty"
	"tuios.dev/shot"
	"tuios.dev/vt"
	"tuios.dev/vt/snapshot"
)

type term struct {
	mu            sync.Mutex
	emu           *vt.Emulator
	trace         bool
	traceOutput   []byte
	traceReplies  []byte
	traceWritten  []byte
	traceWriteErr error

	pty xpty.Pty
	cmd *exec.Cmd

	wmu           sync.Mutex // serialises everything written to the pty
	readDone      chan struct{}
	readErr       error
	closeOnce     sync.Once
	closeErr      error
	waitDone      chan struct{}
	waitErr       error
	cleanupFailed bool
}

func newTerm(cols, rows int) (*term, error) {
	emu := vt.NewEmulator(cols, rows)
	emu.SetScrollbackMaxLines(5000)
	p, err := xpty.NewPty(cols, rows)
	if err != nil {
		return nil, err
	}
	return &term{emu: emu, pty: p, readDone: make(chan struct{}), waitDone: make(chan struct{})}, nil
}

// start launches cmd on the pty and begins pumping its output into the VT.
func (t *term) start(cmd *exec.Cmd) error {
	if err := startOnPty(t.pty, cmd); err != nil {
		return err
	}
	t.cmd = cmd
	go func() { t.waitErr = xpty.WaitProcess(context.Background(), cmd); close(t.waitDone) }()
	go t.pump()
	return nil
}

func (t *term) pump() {
	defer close(t.readDone)
	buf := make([]byte, 32*1024)
	for {
		n, err := t.pty.Read(buf)
		if n > 0 {
			t.feed(buf[:n])
		}
		if err != nil {
			t.mu.Lock()
			t.readErr = err
			t.mu.Unlock()
			return
		}
	}
}

// feed applies output to the VT and sends the VT's own answers back to the pty.
// The answers are taken under the same lock so they leave in the order the VT
// produced them, and written after the lock is released.
func (t *term) feed(b []byte) {
	t.mu.Lock()
	if t.trace {
		t.traceOutput = append(t.traceOutput, b...)
	}
	_, _ = t.emu.Write(b)
	resp := t.emu.TakeResponses()
	t.mu.Unlock()
	if len(resp) > 0 {
		n, err := t.writePTY(resp)
		t.mu.Lock()
		if t.trace {
			t.traceReplies = append(t.traceReplies, resp...)
			t.traceWritten = append(t.traceWritten, resp[:n]...)
			if err != nil {
				t.traceWriteErr = err
			}
		}
		t.mu.Unlock()
	}
}

// Write sends bytes to the child. Terminal answers and typed input share it so
// neither can land in the middle of the other.
func (t *term) writePTY(b []byte) (int, error) {
	t.wmu.Lock()
	defer t.wmu.Unlock()
	n, err := t.pty.Write(b)
	if err == nil && n != len(b) {
		err = io.ErrShortWrite
	}
	return n, err
}

func (t *term) Write(b []byte) error { _, err := t.writePTY(b); return err }

func (t *term) Send(text string) error { return t.Write([]byte(text)) }

func (t *term) Resize(cols, rows int) error {
	if err := t.pty.Resize(cols, rows); err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.emu.Resize(cols, rows)
	return nil
}

func (t *term) size() (int, int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.emu.Width(), t.emu.Height()
}

func (t *term) lines() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return screenLines(t.emu)
}

func (t *term) cursor() (int, int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	pos := t.emu.CursorPosition()
	return pos.X, pos.Y
}

func (t *term) altScreen() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.emu.IsAltScreen()
}

func (t *term) scrollbackLen() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.emu.ScrollbackLen()
}

func (t *term) scrollbackTexts() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]string, 0, t.emu.ScrollbackLen())
	for i := 0; i < t.emu.ScrollbackLen(); i++ {
		var b strings.Builder
		for _, c := range t.emu.ScrollbackLine(i) {
			b.WriteString(c.Content)
		}
		out = append(out, strings.TrimRight(b.String(), " "))
	}
	return out
}

// cellWidth reports the width the VT gave a character at the first cell that
// holds it, and whether it was found.
func (t *term) cellWidth(char string) (int, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for y := 0; y < t.emu.Height(); y++ {
		for x := 0; x < t.emu.Width(); x++ {
			c := t.emu.CellAt(x, y)
			if c != nil && c.Content == char {
				return c.Width, true
			}
		}
	}
	return 0, false
}

func (t *term) rowWrapped(marker string) (bool, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for y := 0; y < t.emu.Height(); y++ {
		var b strings.Builder
		for x := 0; x < t.emu.Width(); x++ {
			if c := t.emu.CellAt(x, y); c != nil {
				b.WriteString(c.Content)
			}
		}
		if strings.Contains(b.String(), marker) {
			wrapped, known := t.emu.RowSoftWrapped(y)
			return wrapped, known
		}
	}
	return false, false
}

func (t *term) modes() map[int]bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.emu.ANSIModes()
}

// grid copies the screen into an independent grid; rendering happens unlocked.
func (t *term) grid() *shot.Grid {
	t.mu.Lock()
	defer t.mu.Unlock()
	return shot.FromScreen(t.emu, shot.XTermPalette())
}

func (t *term) capture(cols, rows, maxScrollback, have int) *snapshot.State {
	t.mu.Lock()
	defer t.mu.Unlock()
	return snapshot.Capture(t.emu, cols, rows, maxScrollback, have)
}

func (t *term) waitFor(wants []string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		lines := t.lines()
		for _, want := range wants {
			if contains(lines, want) {
				return true
			}
		}
		time.Sleep(40 * time.Millisecond)
	}
	return false
}

func (t *term) waitQuiet(quiet, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	last := strings.Join(t.lines(), "\n")
	since := time.Now()
	for time.Now().Before(deadline) {
		time.Sleep(quiet / 4)
		now := strings.Join(t.lines(), "\n")
		if now != last {
			last = now
			since = time.Now()
			continue
		}
		if time.Since(since) >= quiet {
			return true
		}
	}
	return false
}

func (t *term) Close() error {
	t.closeOnce.Do(func() { t.closeErr = t.pty.Close() })
	return t.closeErr
}

func (t *term) shutDown() (pumpDone bool, childExited bool) {
	closeErr := t.Close()
	if closeErr != nil {
		t.cleanupFailed = true
		check("cleanup-close", false, closeErr.Error())
	}
	if t.cmd == nil {
		return true, true
	}
	select {
	case <-t.waitDone:
		childExited = true
	case <-time.After(10 * time.Second):
		t.cleanupFailed = true
		check("cleanup-wait", false, "child did not exit after closing ConPTY")
		if err := t.cmd.Process.Kill(); err != nil {
			fmt.Printf("cleanup kill: %v\n", err)
		}
		select {
		case <-t.waitDone:
			childExited = true
		case <-time.After(10 * time.Second):
			t.cleanupFailed = true
			check("cleanup-reap", false, "child still not reaped")
		}
	}
	select {
	case <-t.readDone:
		pumpDone = true
	case <-time.After(10 * time.Second):
		t.cleanupFailed = true
		check("cleanup-read", false, "read pump did not stop")
	}
	return pumpDone, childExited
}
