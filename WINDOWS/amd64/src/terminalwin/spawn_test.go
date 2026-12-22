//go:build windows

package terminalwin

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/xpty"
)

func TestStartProcess(t *testing.T) {
	for _, tc := range []struct {
		exe  string
		args []string
	}{
		{"cmd.exe", []string{"/d", "/c", "echo %TERMINAL_USE_TEST_MARKER% & cd & exit /b 3"}},
		{"powershell.exe", []string{"-NoLogo", "-NoProfile", "-Command", "Write-Output $env:TERMINAL_USE_TEST_MARKER; (Get-Location).Path; exit 3"}},
	} {
		t.Run(tc.exe, func(t *testing.T) {
			cmd := exec.Command(tc.exe, tc.args...)
			cmd.Dir = filepath.Join(t.TempDir(), "with space")
			if err := os.Mkdir(cmd.Dir, 0700); err != nil {
				t.Fatal(err)
			}
			cmd.Env = append(os.Environ(), "TERMINAL_USE_TEST_MARKER=p1-conpty-child")
			p, err := StartProcess(cmd, 200, 24)
			if err != nil {
				t.Fatal(err)
			}
			observed := make(chan struct{})
			drained := make(chan struct{})
			go func() {
				defer close(drained)
				var output strings.Builder
				found := false
				buf := make([]byte, 4096)
				for {
					n, err := p.Read(buf)
					output.Write(buf[:n])
					text := output.String()
					if !found && strings.Contains(text, "p1-conpty-child") && strings.Contains(text, cmd.Dir) {
						found = true
						close(observed)
					}
					if err != nil {
						return
					}
				}
			}()
			t.Cleanup(func() {
				if err := p.Close(); err != nil {
					t.Error(err)
				}
				select {
				case <-drained:
				case <-time.After(5 * time.Second):
					t.Error("ConPTY output reader did not stop")
				}
			})
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			var exit *exec.ExitError
			if err := xpty.WaitProcess(ctx, cmd); !errors.As(err, &exit) || exit.ExitCode() != 3 {
				t.Fatalf("wait = %v, want child exit code 3", err)
			}
			select {
			case <-observed:
			case <-ctx.Done():
				t.Fatal("child did not report the supplied environment and working directory")
			}
		})
	}
}

func TestStartProcessRejectsMissingDirectory(t *testing.T) {
	cmd := exec.Command("cmd.exe", "/d", "/c", "exit 0")
	cmd.Dir = filepath.Join(t.TempDir(), "missing")
	p, err := StartProcess(cmd, 80, 24)
	if p != nil {
		defer p.Close()
	}
	if err == nil || p != nil || cmd.Process != nil {
		t.Fatalf("invalid directory: ConPTY=%v process=%v error=%v", p != nil, cmd.Process != nil, err)
	}
}
