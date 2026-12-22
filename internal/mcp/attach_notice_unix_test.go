//go:build !windows

package mcp

import (
	"os/exec"
	"strings"
	"testing"
)

func TestAttachCommandPOSIXQuotesPaths(t *testing.T) {
	exe := `/opt/terminal use/terminal-use's`
	path := `/tmp/terminal-use-1000/1234-7's.sock`
	got := attachCommand(exe, 7, path)
	want := `'/opt/terminal use/terminal-use'\''s' attach 7 --socket '/tmp/terminal-use-1000/1234-7'\''s.sock'`
	if got != want {
		t.Fatalf("attach command = %q, want %q", got, want)
	}
	notice := humanAttachNotice(exe, 7, path)
	if !strings.Contains(notice, "run in a POSIX shell:\n    "+want) {
		t.Fatalf("notice missing POSIX command: %s", notice)
	}
	if strings.Contains(notice, "PowerShell") || strings.Contains(notice, "& '") {
		t.Fatalf("Windows syntax leaked into POSIX notice: %s", notice)
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh unavailable; skipped shell syntax check")
	}
	if out, err := exec.Command(sh, "-n", "-c", got).CombinedOutput(); err != nil {
		t.Fatalf("sh -n rejected attach command: %v: %s", err, out)
	}
}
