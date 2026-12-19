package mcp

import (
	"strings"
	"testing"
	"time"

	"terminal-use-go/internal/session"
)

func TestRenderSessionListAttachCommands(t *testing.T) {
	exe := `/opt/terminal use/terminal-use's`
	socket := `/tmp/terminal use/7's.sock`
	command := "sleep 60"
	paths := map[int]string{
		7: socket,
		8: `/tmp/terminal use/8's.sock`,
		9: `/tmp/terminal use/9's.sock`,
	}
	list := []session.Descriptor{
		{ID: 7, Label: "dev server", Shell: "/bin/sh", Cwd: "/work", Theme: "dark", PID: 101, Cols: 100, Rows: 30, LastActivity: time.Now()},
		{ID: 8, Label: "build", Shell: "/bin/sh", Cwd: "/work", Theme: "dark", PID: 102, Cols: 100, Rows: 30, LastActivity: time.Now(), Command: true, CommandText: &command},
		{ID: 10, Label: "no endpoint", Shell: "/bin/sh", Cwd: "/work", Theme: "dark", PID: 103, Cols: 100, Rows: 30, LastActivity: time.Now()},
	}
	tombs := []session.Tombstone{
		{ID: 9, Label: "old", Reason: "shell-exit", At: time.Now().Add(-time.Minute), ExpiresAt: time.Now().Add(time.Hour)},
	}
	lookup := func(id int) (string, bool) {
		path, ok := paths[id]
		return path, ok
	}
	got := renderSessionList(list, tombs, exe, lookup)
	want := "    attach for the human user (" + attachShellName() + "): " + attachCommand(exe, 7, socket)
	if !strings.Contains(got, want) {
		t.Fatalf("live interactive session missing exact attach command:\n%s\nwant line: %s", got, want)
	}
	for _, label := range []string{`[7 ("dev server")]`, `[8 ("build")]`, `[10 ("no endpoint")]`, `[9 ("old")]`} {
		if !strings.Contains(got, label) {
			t.Fatalf("list output missing %s:\n%s", label, got)
		}
	}
	for _, id := range []int{8, 9, 10} {
		path := paths[id]
		if path == "" {
			continue
		}
		if strings.Contains(got, attachCommand(exe, id, path)) {
			t.Fatalf("non-live-interactive session %d received an attach command:\n%s", id, got)
		}
	}
	if strings.Count(got, "attach for the human user") != 1 {
		t.Fatalf("expected one attach command, got:\n%s", got)
	}
	if empty := renderSessionList(nil, nil, exe, lookup); empty != "No sessions. Call terminal_create to spawn one." {
		t.Fatalf("empty list = %q", empty)
	}
}
