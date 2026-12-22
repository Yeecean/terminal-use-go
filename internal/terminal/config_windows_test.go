package terminal

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/xpty"
	"terminal-use-go/WINDOWS/amd64/src/terminalwin"
)

func stringPtr(s string) *string { return &s }

func TestCommandConfig(t *testing.T) {
	parentKey := "TERMINAL_USE_P1_PARENT"
	t.Setenv(parentKey, "parent-value")
	for _, tc := range []struct{ name, shell, command string }{
		{"powershell", "powershell.exe", "Write-Output ($env:TERMINAL_USE_P1_PARENT + '-child'); (Get-Location).Path; Write-Output 'quoted argument value' | Set-Content 'output file.txt'; cmd.exe /d /c exit 3"},
		{"cmd", "cmd.exe", "echo %TERMINAL_USE_P1_PARENT%-child & cd & echo quoted argument value | findstr quoted > \"output file.txt\" & exit /b 3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "working directory with spaces")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			cmd, err := commandFor(Config{Shell: tc.shell, Command: stringPtr(tc.command), Cwd: dir, Env: map[string]string{strings.ToLower(parentKey): "override"}, Login: true})
			if err != nil {
				t.Fatal(err)
			}
			pty, err := terminalwin.StartProcess(cmd, 160, 30)
			if err != nil {
				t.Fatal(err)
			}
			var output strings.Builder
			var mu sync.Mutex
			done := make(chan struct{})
			go func() {
				defer close(done)
				b := make([]byte, 4096)
				for {
					n, e := pty.Read(b)
					if n > 0 {
						mu.Lock()
						output.Write(b[:n])
						mu.Unlock()
					}
					if e != nil {
						return
					}
				}
			}()
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			err = xpty.WaitProcess(ctx, cmd)
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 3 {
				t.Errorf("exit = %v, want 3", err)
			}
			deadline := time.Now().Add(5 * time.Second)
			for time.Now().Before(deadline) {
				mu.Lock()
				found := strings.Contains(output.String(), "override-child") && strings.Contains(output.String(), dir)
				mu.Unlock()
				if found {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			if err := pty.Close(); err != nil {
				t.Error(err)
			}
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("reader did not stop")
			}
			mu.Lock()
			got := output.String()
			mu.Unlock()
			if !strings.Contains(got, "override-child") || !strings.Contains(got, dir) {
				t.Fatalf("output missing environment or cwd: %q", got)
			}
			file, err := os.ReadFile(filepath.Join(dir, "output file.txt"))
			if err != nil || !strings.Contains(string(file), "quoted argument value") {
				t.Logf("terminal output=%q", got)
				t.Errorf("pipe and redirection output=%q err=%v", file, err)
			}
			if got := os.Getenv(parentKey); got != "parent-value" {
				t.Errorf("parent environment changed: %q", got)
			}
		})
	}
}

func TestCommandForArgumentsAndValidation(t *testing.T) {
	command := `echo "a b" | more > "out file"`
	for _, tc := range []struct {
		shell   string
		command *string
		login   bool
		want    []string
	}{
		{`C:\Program Files\PowerShell\7\pwsh.exe`, nil, true, []string{"-NoLogo"}},
		{"cmd.exe", &command, true, []string{"/d", "/s", "/c", command}},
		{"custom-shell.exe", &command, true, []string{"-l", "-c", command}},
	} {
		cmd, err := commandFor(Config{Shell: tc.shell, Command: tc.command, Login: tc.login})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Join(cmd.Args[1:], "\x00") != strings.Join(tc.want, "\x00") {
			t.Errorf("%s args=%q want=%q", tc.shell, cmd.Args[1:], tc.want)
		}
	}
	for _, env := range []map[string]string{{"BAD=KEY": "x"}, {"BAD": "x\x00y"}, {"": "x"}} {
		if _, err := commandFor(Config{Env: env}); err == nil {
			t.Errorf("accepted invalid environment %q", env)
		}
	}
}

func TestSpawnedShellOmitsHTTPToken(t *testing.T) {
	t.Setenv("Terminal_Use_Http_Token", "secret-http-token")
	command := `set TERMINAL_USE_HTTP_TOKEN & echo %P3_VISIBLE%`
	term, err := Start(Config{Shell: "cmd.exe", Command: &command, Cols: 100, Rows: 30, Scrollback: 100, Env: map[string]string{"P3_VISIBLE": "p3-visible-value"}})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	if _, err = term.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	screen := strings.Join(term.Screen(), "\n")
	if strings.Contains(screen, "secret-http-token") || strings.Contains(strings.ToUpper(screen), "TERMINAL_USE_HTTP_TOKEN=") {
		t.Fatalf("token leaked into the shell: %q", screen)
	}
	if !strings.Contains(screen, "p3-visible-value") {
		t.Fatalf("explicit env missing: %q", screen)
	}
}
