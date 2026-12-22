//go:build linux

package terminal

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"terminal-use-go/linux/common/src/terminallinux"
)

type linuxProcessInfo struct {
	state byte
	pgrp  int
	sid   int
}

func readLinuxProcessInfo(pid int) (linuxProcessInfo, error) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return linuxProcessInfo{}, err
	}
	text := string(data)
	end := strings.LastIndexByte(text, ')')
	if end < 0 || end+2 >= len(text) {
		return linuxProcessInfo{}, errors.New("malformed /proc stat")
	}
	fields := strings.Fields(text[end+2:])
	if len(fields) < 4 {
		return linuxProcessInfo{}, errors.New("short /proc stat")
	}
	pgrp, err := strconv.Atoi(fields[2])
	if err != nil {
		return linuxProcessInfo{}, err
	}
	sid, err := strconv.Atoi(fields[3])
	if err != nil {
		return linuxProcessInfo{}, err
	}
	return linuxProcessInfo{state: fields[0][0], pgrp: pgrp, sid: sid}, nil
}

func linuxProcessRunning(pid int) bool {
	info, err := readLinuxProcessInfo(pid)
	return err == nil && info.state != 'Z' && info.state != 'X'
}

func waitLinuxProcessGone(t *testing.T, pid int, timeout time.Duration) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if !linuxProcessRunning(pid) {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return !linuxProcessRunning(pid)
}

func registerLinuxProcessCleanup(t *testing.T, sid, pid int) {
	t.Helper()
	t.Cleanup(func() {
		info, err := readLinuxProcessInfo(pid)
		if err == nil && info.sid == sid && info.state != 'Z' && info.state != 'X' {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
}

func linuxScreenText(term *Terminal) string {
	return strings.Join(term.Screen(), "\n")
}

func waitLinuxScreenPID(t *testing.T, term *Terminal, prefix string) int {
	t.Helper()
	pattern := regexp.MustCompile(prefix + `(\d+)`)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if match := pattern.FindStringSubmatch(linuxScreenText(term)); len(match) == 2 {
			pid, err := strconv.Atoi(match[1])
			if err != nil {
				t.Fatalf("invalid pid in %q: %v", match[0], err)
			}
			return pid
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("missing %s pid on screen: %q", prefix, linuxScreenText(term))
	return 0
}

func waitLinuxScreenText(t *testing.T, term *Terminal, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(linuxScreenText(term), want) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("missing %q on screen: %q", want, linuxScreenText(term))
}

func TestLinuxCloseCleansInteractiveBackgroundJob(t *testing.T) {
	term, err := Start(Config{Shell: "/bin/sh", Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = term.Close() })
	sid := term.PID()

	if err = term.TypeText(context.Background(), "set -m; (trap '' TERM HUP; exec sleep 60) & echo IBG-$!\n"); err != nil {
		t.Fatal(err)
	}
	child := waitLinuxScreenPID(t, term, "IBG-")
	registerLinuxProcessCleanup(t, sid, child)
	info, err := readLinuxProcessInfo(child)
	if err != nil {
		t.Fatal(err)
	}
	if info.sid != sid {
		t.Fatalf("background child session=%d, want %d", info.sid, sid)
	}
	if info.pgrp == sid {
		t.Fatalf("background child remained in shell process group %d; job control was not active", info.pgrp)
	}

	closed := make(chan error, 1)
	go func() { closed <- term.Close() }()
	select {
	case err = <-closed:
		if err != nil {
			t.Fatalf("Close: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not finish")
	}
	if !waitLinuxProcessGone(t, child, 2*time.Second) {
		t.Fatalf("interactive background process %d survived Close", child)
	}
}

func TestLinuxNaturalShellExitCleansInteractiveBackgroundJob(t *testing.T) {
	term, err := Start(Config{Shell: "/bin/sh", Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = term.Close() })
	sid := term.PID()

	if err = term.TypeText(context.Background(), "set -m; (trap '' TERM HUP; exec sleep 60) & echo EBG-$!\n"); err != nil {
		t.Fatal(err)
	}
	child := waitLinuxScreenPID(t, term, "EBG-")
	registerLinuxProcessCleanup(t, sid, child)
	info, err := readLinuxProcessInfo(child)
	if err != nil {
		t.Fatal(err)
	}
	if info.sid != sid || info.pgrp == sid {
		t.Fatalf("background child stat=%+v, want session %d and distinct process group", info, sid)
	}

	if err = term.TypeText(context.Background(), "exit\n"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err = term.Wait(ctx); err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if !waitLinuxProcessGone(t, child, 2*time.Second) {
		t.Fatalf("interactive background process %d survived natural shell exit", child)
	}
}

func TestLinuxCommandExitCleansStubbornBackgroundDescendant(t *testing.T) {
	command := `(trap '' TERM HUP; exec sleep 60) & child=$!; echo CBG-$child; exit 0`
	term, err := Start(Config{Shell: "/bin/sh", Command: &command, Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = term.Close() })
	sid := term.PID()

	child := waitLinuxScreenPID(t, term, "CBG-")
	registerLinuxProcessCleanup(t, sid, child)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result, err := term.Wait(ctx)
	if err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if result.ExitCode != 0 {
		t.Fatalf("result=%+v", result)
	}
	if !waitLinuxProcessGone(t, child, 2*time.Second) {
		t.Fatalf("command background process %d survived natural exit", child)
	}
}

func TestLinuxCloseSparesUnrelatedProcess(t *testing.T) {
	unrelated := exec.Command("/bin/sh", "-c", "sleep 60")
	unrelated.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := unrelated.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = syscall.Kill(-unrelated.Process.Pid, syscall.SIGKILL)
		_ = unrelated.Wait()
	})

	term, err := Start(Config{Shell: "/bin/sh", Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	if err = term.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	if !linuxProcessRunning(unrelated.Process.Pid) {
		t.Fatal("Close terminated an unrelated process group")
	}
}

func TestLinuxCloseSendsTermToForegroundAndBackgroundJobs(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "signal-job.sh")
	if err := os.WriteFile(script, []byte(`#!/bin/sh
trap 'printf TERM > "$1"; exit 0' TERM
trap 'printf HUP > "$2"; exit 0' HUP
printf '%s\n' "$3"
while :; do sleep 1; done
`), 0o700); err != nil {
		t.Fatal(err)
	}
	quote := func(value string) string {
		return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
	}
	bgTerm, bgHup := filepath.Join(dir, "bg-term"), filepath.Join(dir, "bg-hup")
	fgTerm, fgHup := filepath.Join(dir, "fg-term"), filepath.Join(dir, "fg-hup")

	term, err := Start(Config{Shell: "/bin/sh", Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = term.Close() })
	sid := term.PID()
	bgCommand := strings.Join([]string{quote(script), quote(bgTerm), quote(bgHup), "IBG-READY"}, " ")
	if err = term.TypeText(context.Background(), "set -m; "+bgCommand+" & echo IBG-$!\n"); err != nil {
		t.Fatal(err)
	}
	child := waitLinuxScreenPID(t, term, "IBG-")
	registerLinuxProcessCleanup(t, sid, child)
	waitLinuxScreenText(t, term, "IBG-READY")

	fgCommand := strings.Join([]string{quote(script), quote(fgTerm), quote(fgHup), "FG-READY"}, " ")
	if err = term.TypeText(context.Background(), fgCommand+"\n"); err != nil {
		t.Fatal(err)
	}
	waitLinuxScreenText(t, term, "FG-READY")

	closed := make(chan error, 1)
	go func() { closed <- term.Close() }()
	select {
	case err = <-closed:
		if err != nil {
			t.Fatalf("Close: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not finish")
	}
	for _, marker := range []string{bgTerm, fgTerm} {
		data, readErr := os.ReadFile(marker)
		if readErr != nil || string(data) != "TERM" {
			t.Fatalf("marker %s=%q err=%v", marker, data, readErr)
		}
	}
	for _, marker := range []string{bgHup, fgHup} {
		if _, statErr := os.Stat(marker); statErr == nil {
			t.Fatalf("unexpected HUP marker %s", marker)
		}
	}
}

func TestLinuxTerminationFallbackKeepsLeaderAnchored(t *testing.T) {
	originalOpen, originalRead := terminallinux.OpenPidfd, terminallinux.ReadProc
	t.Cleanup(func() {
		terminallinux.OpenPidfd, terminallinux.ReadProc = originalOpen, originalRead
	})

	cases := []struct {
		name        string
		install     func()
		wantErr     error
		wantNoError bool
	}{
		{
			name: "pidfd unsupported",
			install: func() {
				terminallinux.OpenPidfd = func(int, int) (int, error) { return -1, syscall.ENOSYS }
			},
			wantNoError: true,
		},
		{
			name: "pidfd descriptor exhausted",
			install: func() {
				terminallinux.OpenPidfd = func(int, int) (int, error) { return -1, syscall.EMFILE }
			},
			wantErr: syscall.EMFILE,
		},
		{
			name: "proc unreadable",
			install: func() {
				terminallinux.ReadProc = func(string) ([]os.DirEntry, error) { return nil, syscall.EACCES }
			},
			wantErr: syscall.EACCES,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			terminallinux.OpenPidfd, terminallinux.ReadProc = originalOpen, originalRead
			command := `(trap '' TERM HUP; exec sleep 60) & printf 'FALLBACK-%s\n' "$!"; wait`
			term, err := Start(Config{Shell: "/bin/sh", Command: &command, Cols: 80, Rows: 24})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = term.Close() })
			sid := term.PID()
			child := waitLinuxScreenPID(t, term, "FALLBACK-")
			registerLinuxProcessCleanup(t, sid, child)
			tc.install()

			closed := make(chan error, 1)
			go func() { closed <- term.Close() }()
			select {
			case err = <-closed:
			case <-time.After(5 * time.Second):
				t.Fatal("Close did not finish")
			}
			if tc.wantNoError {
				if err != nil {
					t.Fatalf("Close: %v", err)
				}
			} else if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Close error=%v, want %v", err, tc.wantErr)
			}
			if !waitLinuxProcessGone(t, child, 2*time.Second) {
				t.Fatalf("fallback left process %d running", child)
			}
			if linuxProcessRunning(sid) {
				t.Fatalf("fallback left leader %d running", sid)
			}
			terminallinux.OpenPidfd, terminallinux.ReadProc = originalOpen, originalRead
		})
	}
}
