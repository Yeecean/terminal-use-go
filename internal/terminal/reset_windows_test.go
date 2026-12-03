package terminal

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSoftResetKeepsProcessAndState(t *testing.T) {
	term, err := Start(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	pid := term.cmd.Process.Pid
	dir := t.TempDir()
	command := fmt.Sprintf("Set-Location '%s'; $p1keep = 6 * 7; Write-Output ('p1-before-' + $p1keep)\r", strings.ReplaceAll(dir, "'", "''"))
	if err = term.Write(context.Background(), []byte(command)); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, term, "p1-before-42")
	if err = term.SoftReset(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if outcome, err := term.WaitQuiet(ctx, 400*time.Millisecond); err != nil || !outcome.Quiet {
		t.Fatalf("settle=%+v err=%v", outcome, err)
	}
	if strings.Contains(strings.Join(term.Screen(), "\n"), "p1-before-42") {
		t.Fatal("old screen remained after reset")
	}
	if term.cmd.Process.Pid != pid {
		t.Fatal("soft reset replaced process")
	}
	if err = term.Write(context.Background(), []byte("Write-Output ('p1-after-' + $p1keep); (Get-Location).Path\r")); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, term, "p1-after-42")
	waitScreen(t, term, filepath.Clean(dir))
}
