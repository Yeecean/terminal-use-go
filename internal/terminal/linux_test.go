//go:build linux

package terminal

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"terminal-use-go/linux/common/src/terminallinux"
)

func linuxPlatformForTest(t *testing.T, term *Terminal) *terminallinux.Platform {
	t.Helper()
	p, ok := term.plat.(*terminallinux.Platform)
	if !ok {
		t.Fatalf("terminal platform is %T, want *terminallinux.Platform", term.plat)
	}
	return p
}

func linuxWaitScreen(t *testing.T, term *Terminal, want string) {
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

func TestLinuxCommandSessionAndFinalDrain(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "working directory with spaces")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	command := `i=1; while [ "$i" -le 3000 ]; do echo "line-$i"; i=$((i+1)); done; printf 'cwd=%s\n' "$PWD"; printf 'TERM_VALUE=%s\n' "$TERM"; echo "FINAL-$TERMINAL_USE_P1_PARENT"; exit 7`
	t.Setenv("TERMINAL_USE_P1_PARENT", "parent")
	term, err := Start(Config{Shell: "/bin/sh", Command: &command, Cwd: dir, Env: map[string]string{"TERMINAL_USE_P1_PARENT": "override"}, Cols: 100, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	result, err := term.Wait(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 7 || result.Err != nil {
		t.Fatalf("result=%+v", result)
	}
	screen := strings.Join(term.Screen(), "\n")
	if !strings.Contains(screen, "FINAL-override") || !strings.Contains(screen, "cwd="+dir) || !strings.Contains(screen, "TERM_VALUE=xterm-256color") {
		t.Fatalf("final screen=%q", screen)
	}
	if err = term.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestLinuxInteractiveResizeAndSoftReset(t *testing.T) {
	term, err := Start(Config{Shell: "/bin/sh", Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = term.Close() })
	if err = term.TypeText(context.Background(), "value=6; echo FIRST-$(($value*7))\n"); err != nil {
		t.Fatal(err)
	}
	linuxWaitScreen(t, term, "FIRST-42")
	if err = term.TypeText(context.Background(), "value=$((value+1)); echo SECOND-$value\n"); err != nil {
		t.Fatal(err)
	}
	linuxWaitScreen(t, term, "SECOND-7")
	if err = term.TypeText(context.Background(), "stty size\n"); err != nil {
		t.Fatal(err)
	}
	linuxWaitScreen(t, term, "24 80")
	if err = term.Resize(100, 20); err != nil {
		t.Fatal(err)
	}
	if err = term.TypeText(context.Background(), "stty size\n"); err != nil {
		t.Fatal(err)
	}
	linuxWaitScreen(t, term, "20 100")
	if err = term.SoftReset(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err = term.TypeText(context.Background(), "echo RESET-$value\n"); err != nil {
		t.Fatal(err)
	}
	linuxWaitScreen(t, term, "RESET-7")
}

func TestLinuxCloseCleansProcessGroupAndInterruptsPTY(t *testing.T) {
	command := `sleep 30 & child=$!; echo "CHILD-$child"; sleep 30 & wait`
	term, err := Start(Config{Shell: "/bin/sh", Command: &command, Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	linuxWaitScreen(t, term, "CHILD-")
	matches := regexp.MustCompile(`CHILD-(\d+)`).FindStringSubmatch(strings.Join(term.Screen(), "\n"))
	if len(matches) != 2 {
		t.Fatalf("child pid missing: %q", term.Screen())
	}
	child, err := strconv.Atoi(matches[1])
	if err != nil {
		t.Fatal(err)
	}
	writeDone := make(chan error, 1)
	go func() { writeDone <- term.Write(context.Background(), bytes.Repeat([]byte("x"), 1<<20)) }()
	time.Sleep(30 * time.Millisecond)
	closeDone := make(chan error, 1)
	go func() { closeDone <- term.Close() }()
	select {
	case err = <-closeDone:
		if err != nil {
			t.Fatalf("close: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not interrupt blocked PTY read/write")
	}
	if _, err = linuxPlatformForTest(t, term).MasterFile().Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("master descriptor still open after Close: %v", err)
	}
	select {
	case <-writeDone:
	case <-time.After(2 * time.Second):
		t.Fatal("Write remained blocked after Close")
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if errors.Is(syscall.Kill(child, 0), syscall.ESRCH) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = syscall.Kill(child, syscall.SIGKILL)
	t.Fatalf("background process %d survived Close", child)
}

func TestLinuxCloseAfterExitAndTokenFilter(t *testing.T) {
	t.Setenv(AuthTokenEnv, "secret-http-token")
	command := `printf 'TOKEN=<%s> VISIBLE=<%s>\n' "$TERMINAL_USE_HTTP_TOKEN" "$VISIBLE"; exit 0`
	term, err := Start(Config{Shell: "/bin/sh", Command: &command, Env: map[string]string{"VISIBLE": "ok", AuthTokenEnv: "injected-secret"}, Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err = term.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	screen := strings.Join(term.Screen(), "\n")
	if strings.Contains(screen, "secret-http-token") || strings.Contains(screen, "injected-secret") || !strings.Contains(screen, "TOKEN=<> VISIBLE=<ok>") {
		t.Fatalf("environment screen=%q", screen)
	}
	if err = term.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestLinuxPTYNonblockingAndInterruptibleRead(t *testing.T) {
	term, err := Start(Config{Shell: "/bin/sh", Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	flags, err := unix.FcntlInt(uintptr(linuxPlatformForTest(t, term).MasterFD()), unix.F_GETFL, 0)
	if err != nil {
		_ = term.Close()
		t.Fatal(err)
	}
	if flags&unix.O_NONBLOCK == 0 {
		_ = term.Close()
		t.Fatalf("PTY master is blocking: flags=0x%x", flags)
	}
	if err = term.Resize(90, 20); err != nil {
		_ = term.Close()
		t.Fatal(err)
	}
	flags, err = unix.FcntlInt(uintptr(linuxPlatformForTest(t, term).MasterFD()), unix.F_GETFL, 0)
	if err != nil || flags&unix.O_NONBLOCK == 0 {
		_ = term.Close()
		t.Fatalf("Resize reset PTY to blocking mode: flags=0x%x err=%v", flags, err)
	}
	if err = term.closeOutput(); err != nil {
		_ = term.Close()
		t.Fatalf("cancel output: %v", err)
	}
	select {
	case <-term.readDone:
	case <-time.After(2 * time.Second):
		_ = term.Close()
		t.Fatal("blocked PTY read was not interrupted")
	}
	if _, err = linuxPlatformForTest(t, term).MasterFile().Stat(); err != nil {
		_ = term.Close()
		t.Fatalf("master closed before all I/O loops stopped: %v", err)
	}
	if err = term.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = linuxPlatformForTest(t, term).MasterFile().Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("master not closed after terminal Close: %v", err)
	}
}

func TestLinuxRepeatedCloseReleasesDescriptors(t *testing.T) {
	before := descriptorCount(t)
	for i := 0; i < 30; i++ {
		command := `exit 0`
		term, err := Start(Config{Shell: "/bin/sh", Command: &command, Cols: 80, Rows: 24})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, err = term.Wait(ctx)
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		if err = term.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err = linuxPlatformForTest(t, term).MasterFile().Stat(); !errors.Is(err, os.ErrClosed) {
			t.Fatalf("round %d left master open: %v", i, err)
		}
	}
	after := descriptorCount(t)
	if after > before {
		t.Fatalf("descriptor count grew from %d to %d", before, after)
	}
}

func descriptorCount(t *testing.T) int {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Skipf("cannot inspect descriptors: %v", err)
	}
	return len(entries)
}

func TestLinuxWaitAndScreenshotFallback(t *testing.T) {
	command := `sleep 0.1; printf '等待 GRAPHIC-OK\n'; exit 4`
	term, err := Start(Config{Shell: "/bin/sh", Command: &command, Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = term.Close() })
	timeout := 5000
	result, err := term.WaitFor(context.Background(), WaitRequest{Pattern: strPtrForTest("GRAPHIC-OK"), TimeoutMS: &timeout})
	if err != nil || !result.Matched {
		t.Fatalf("pattern wait=%+v err=%v", result, err)
	}
	result, err = term.WaitFor(context.Background(), WaitRequest{TimeoutMS: &timeout})
	if err != nil || result.TimedOut || !result.Exited || result.Result.ExitCode != 4 {
		t.Fatalf("command wait=%+v err=%v", result, err)
	}
	shot, err := term.ScreenshotPNG(0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(shot.PNG, []byte("\x89PNG\r\n\x1a\n")) || len(shot.PNG) == 0 {
		t.Fatal("screenshot is not a PNG")
	}
	if len(fallbackFonts()) == 0 {
		t.Log("no system CJK font found; screenshot used built-in fallback")
	}
}

func TestLinuxShellConfigAndDefaults(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	if got := DefaultShell(); got != "/bin/sh" {
		t.Fatalf("DefaultShell=%q", got)
	}
	t.Setenv("SHELL", "")
	if got := DefaultShell(); got != "/bin/bash" && got != "/bin/sh" {
		t.Fatalf("fallback DefaultShell=%q", got)
	}
	command := "printf ok"
	cmd, err := commandFor(Config{Shell: "/bin/sh", Command: &command, Login: true, Env: map[string]string{"VISIBLE": "yes"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/bin/sh", "-l", "-c", command}
	if strings.Join(cmd.Args, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("args=%q want=%q", cmd.Args, want)
	}
	if _, err = commandFor(Config{Env: map[string]string{"BAD=KEY": "x"}}); err == nil {
		t.Fatal("accepted invalid environment key")
	}
	foundTerm := false
	for _, env := range cmd.Env {
		if strings.HasPrefix(env, AuthTokenEnv+"=") {
			t.Fatalf("token leaked in child env: %q", env)
		}
		if env == "TERM=xterm-256color" {
			foundTerm = true
		}
	}
	if !foundTerm {
		t.Fatalf("child TERM missing: %q", cmd.Env)
	}
}

func TestLinuxFontFallbackMissingFile(t *testing.T) {
	if fonts := terminallinux.LoadFirstFont([]string{filepath.Join(t.TempDir(), "missing.ttc")}); len(fonts) != 0 {
		t.Fatalf("missing font returned %d entries", len(fonts))
	}
}

func strPtrForTest(value string) *string { return &value }
