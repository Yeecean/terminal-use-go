//go:build linux

package terminal

import (
	"context"
	"strings"
	"testing"
)

func TestStartProcessSpecPassesFixedArgvWithoutShell(t *testing.T) {
	term, err := StartProcessSpec(ProcessSpec{
		Executable:  "/bin/sh",
		Args:        []string{"-c", "printf '%s\\n' \"$1\"", "argv-test", "fixed value"},
		Cols:        80,
		Rows:        24,
		Interactive: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = term.Close() })
	if term.IsCommand() {
		t.Fatal("interactive process was classified as a command")
	}
	if _, err := term.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(term.Screen(), "\n"); !strings.Contains(got, "fixed value") {
		t.Fatalf("screen=%q", got)
	}
}
