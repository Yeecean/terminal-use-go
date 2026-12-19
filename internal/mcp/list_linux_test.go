//go:build linux

package mcp

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"terminal-use-go/internal/attach"
	"terminal-use-go/internal/session"
	"terminal-use-go/internal/terminal"
)

func TestListUsesHubPathWithoutCreatingEndpoint(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	manager, err := session.New(session.Options{})
	if err != nil {
		t.Fatal(err)
	}
	hub := attach.NewHub(manager)
	t.Cleanup(func() {
		hub.Close()
		_ = manager.Close()
	})
	server, err := New(manager, terminal.Config{Shell: sh, Cwd: t.TempDir(), Cols: 80, Rows: 24, Scrollback: 100}, hub)
	if err != nil {
		t.Fatal(err)
	}

	untracked, err := manager.Create(ctx, terminal.Config{Shell: sh, Cwd: t.TempDir(), Cols: 80, Rows: 24, Scrollback: 100}, "untracked")
	if err != nil {
		t.Fatal(err)
	}
	untrackedPath := attach.PipePath(os.Getpid(), untracked.ID())
	if _, err := os.Lstat(untrackedPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected endpoint before list: %v", err)
	}
	if _, ok := hub.Path(untracked.ID()); ok {
		t.Fatal("untracked session unexpectedly has a Hub path")
	}

	listed := listText(t, server)
	if strings.Contains(listed, "attach for the human user") {
		t.Fatalf("list synthesized an attach command without an endpoint:\n%s", listed)
	}
	if _, err := os.Lstat(untrackedPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("list created an attach endpoint: %v", err)
	}
	if _, ok := hub.Path(untracked.ID()); ok {
		t.Fatal("list created a Hub listener")
	}

	label := "shared shell"
	created, _, err := server.create(ctx, nil, createArgs{Label: &label})
	if err != nil {
		t.Fatal(err)
	}
	live := manager.List()
	if len(live) != 2 {
		t.Fatalf("live sessions = %d, want 2", len(live))
	}
	createdID := live[1].ID
	actualPaths, err := attach.FindPipes(createdID)
	if err != nil || len(actualPaths) != 1 {
		t.Fatalf("actual attach paths = %v, err = %v", actualPaths, err)
	}
	actualPath := actualPaths[0]
	recordedPath, ok := hub.Path(createdID)
	if !ok || recordedPath != actualPath {
		t.Fatalf("Hub.Path(%d) = %q, %t; actual listener = %q", createdID, recordedPath, ok, actualPath)
	}

	wantCommand := attachCommand(executablePath(), createdID, actualPath)
	if createdText := toolText(created); !strings.Contains(createdText, wantCommand) {
		t.Fatalf("create notice missing exact command:\n%s", createdText)
	}
	listed = listText(t, server)
	if got := extractAttachCommand(t, listed); got != wantCommand {
		t.Fatalf("listed attach command = %q, want %q\n%s", got, wantCommand, listed)
	}
	if got := listText(t, server); !strings.Contains(got, wantCommand) {
		t.Fatalf("repeated list changed attach command:\n%s", got)
	}
	if checked, err := exec.Command(sh, "-n", "-c", wantCommand).CombinedOutput(); err != nil {
		t.Fatalf("listed POSIX command is not runnable syntax: %v: %s", err, checked)
	}

	if _, _, err := server.destroy(ctx, nil, idArgs{SessionID: createdID}); err != nil {
		t.Fatal(err)
	}
	if _, ok := hub.Path(createdID); ok {
		t.Fatal("Hub.Path remained after destroy")
	}
	if remaining, err := attach.FindPipes(createdID); err != nil || len(remaining) != 0 {
		t.Fatalf("attach paths after destroy = %v, err = %v", remaining, err)
	}
	listed = listText(t, server)
	if strings.Contains(listed, "attach for the human user") {
		t.Fatalf("destroyed session remained in list attach commands:\n%s", listed)
	}
}

func TestHubPathClearsAfterTombstoneExpiry(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh unavailable")
	}
	retention := 50 * time.Millisecond
	disabledSweep := time.Duration(0)
	manager, err := session.New(session.Options{
		KeepAlive:          false,
		TombstoneRetention: retention,
		SweepInterval:      &disabledSweep,
	})
	if err != nil {
		t.Fatal(err)
	}
	hub := attach.NewHub(manager)
	t.Cleanup(func() {
		hub.Close()
		_ = manager.Close()
	})
	sess, err := manager.Create(context.Background(), terminal.Config{Shell: sh, Cwd: t.TempDir(), Cols: 80, Rows: 24, Scrollback: 100}, "exit")
	if err != nil {
		t.Fatal(err)
	}
	path, err := hub.Start(sess.ID())
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := hub.Path(sess.ID()); !ok || got != path {
		t.Fatalf("Hub.Path(%d) = %q, %t; want %q, true", sess.ID(), got, ok, path)
	}
	if err := sess.Use(context.Background(), func(term *terminal.Terminal) error {
		return term.TypeText(context.Background(), "exit\n")
	}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		found := false
		for _, tomb := range manager.Tombstones() {
			if tomb.ID == sess.ID() {
				found = true
				break
			}
		}
		if found {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("session %d was not tombstoned after exit", sess.ID())
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, ok := hub.Path(sess.ID()); !ok {
		t.Fatal("Hub.Path disappeared while its tombstone was still reserved")
	}
	time.Sleep(2 * retention)
	if err := manager.Sweep(); err != nil {
		t.Fatal(err)
	}
	for {
		if _, ok := hub.Path(sess.ID()); !ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("Hub.Path for expired session %d remained registered", sess.ID())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func listText(t *testing.T, server *Server) string {
	t.Helper()
	result, _, err := server.list(context.Background(), nil, noArgs{})
	if err != nil {
		t.Fatal(err)
	}
	return toolText(result)
}

func toolText(result *sdk.CallToolResult) string {
	var text strings.Builder
	for _, content := range result.Content {
		if value, ok := content.(*sdk.TextContent); ok {
			text.WriteString(value.Text)
		}
	}
	return text.String()
}

func extractAttachCommand(t *testing.T, listed string) string {
	t.Helper()
	prefix := "    attach for the human user (" + attachShellName() + "): "
	for _, line := range strings.Split(listed, "\n") {
		if strings.HasPrefix(line, prefix) {
			return strings.TrimPrefix(line, prefix)
		}
	}
	t.Fatalf("list output missing human attach command:\n%s", listed)
	return ""
}
