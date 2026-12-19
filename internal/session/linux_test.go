//go:build linux

package session

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"terminal-use-go/internal/terminal"
)

func linuxWaitForScreen(t *testing.T, term *terminal.Terminal, want string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(strings.Join(term.Screen(), "\n"), want) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("missing %q on screen: %q", want, term.Screen())
}

func TestLinuxManagerDefaultShellAndCleanup(t *testing.T) {
	interval := time.Duration(0)
	manager, err := New(Options{SweepInterval: &interval})
	if err != nil {
		t.Fatal(err)
	}
	sess, err := manager.Create(context.Background(), terminal.Config{}, "default")
	if err != nil {
		t.Fatal(err)
	}
	list := manager.List()
	if len(list) != 1 || list[0].Shell != terminal.DefaultShell() || list[0].ID != sess.ID() {
		t.Fatalf("list=%+v default=%q", list, terminal.DefaultShell())
	}
	if err = manager.Destroy(sess.ID()); err != nil {
		t.Fatal(err)
	}
	if err = manager.Destroy(sess.ID()); !errors.Is(err, ErrUnknown) {
		t.Fatalf("second destroy=%v", err)
	}
	if err = manager.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestLinuxManagerHardResetAndShellRevival(t *testing.T) {
	manager, err := New(Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Close() })
	command := `printf 'COMMAND-OK\n'`
	sess, err := manager.Create(context.Background(), terminal.Config{Shell: "/bin/sh", Command: &command}, "command")
	if err != nil {
		t.Fatal(err)
	}
	old, err := sess.View()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err = old.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	oldPID := old.PID()
	if err = sess.HardReset(context.Background(), ResetOverrides{}); err != nil {
		t.Fatal(err)
	}
	fresh, err := sess.View()
	if err != nil {
		t.Fatal(err)
	}
	if fresh.PID() == oldPID {
		t.Fatalf("hard reset kept pid %d", oldPID)
	}
	if _, err = fresh.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	linuxWaitForScreen(t, fresh, "COMMAND-OK")

	shell, err := manager.Create(context.Background(), terminal.Config{Shell: "/bin/sh"}, "shell")
	if err != nil {
		t.Fatal(err)
	}
	term, err := shell.View()
	if err != nil {
		t.Fatal(err)
	}
	if err = term.TypeText(context.Background(), "exit\n"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-term.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("shell did not exit")
	}
	revived, tomb, err := manager.Prepare(context.Background(), shell.ID())
	if err != nil {
		t.Fatal(err)
	}
	if revived == nil || tomb == nil || tomb.Reason != "shell-exit" {
		t.Fatalf("revival=%v tomb=%+v", revived, tomb)
	}
	revivedTerm, err := revived.View()
	if err != nil {
		t.Fatal(err)
	}
	if err = revivedTerm.TypeText(context.Background(), "echo REVIVED-OK\n"); err != nil {
		t.Fatal(err)
	}
	linuxWaitForScreen(t, revivedTerm, "REVIVED-OK")
}
