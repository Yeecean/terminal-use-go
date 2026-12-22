//go:build windows

package mcp

import (
	"strings"
	"testing"
)

func TestAttachCommandWindowsQuotesPaths(t *testing.T) {
	exe := `C:\Program Files\terminal-use's\terminal-use.exe`
	path := `\\.\pipe\terminal-use-1234-7`
	got := attachCommand(exe, 7, path)
	want := `& 'C:\Program Files\terminal-use''s\terminal-use.exe' attach 7 --socket '\\.\pipe\terminal-use-1234-7'`
	if got != want {
		t.Fatalf("attach command = %q, want %q", got, want)
	}
	notice := humanAttachNotice(exe, 7, path)
	if !strings.Contains(notice, "run in PowerShell:\n    "+want) {
		t.Fatalf("notice missing Windows command: %s", notice)
	}
}
