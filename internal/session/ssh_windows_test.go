package session

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"terminal-use-go/internal/terminal"
)

func psLiteral(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func waitSSHText(t *testing.T, term *terminal.Terminal, want string, lastOnly bool, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		lines := term.Screen()
		for i := len(lines) - 1; i >= 0; i-- {
			line := strings.TrimSpace(lines[i])
			if line == "" {
				continue
			}
			if line == want {
				return
			}
			if lastOnly {
				break
			}
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatalf("SSH session did not show expected marker %q", want)
}

func TestWindowsSessionSSH(t *testing.T) {
	host, user, key := os.Getenv("P1_SSH_HOST"), os.Getenv("P1_SSH_USER"), os.Getenv("P1_SSH_KEY")
	port, known := os.Getenv("P1_SSH_PORT"), os.Getenv("P1_SSH_KNOWN_HOSTS")
	if host == "" || user == "" || key == "" || known == "" {
		t.Skip("authorized SSH test host, user, key and known-hosts file required")
	}
	if strings.HasPrefix(user, "-") || strings.ContainsAny(user, "@\r\n") || strings.ContainsAny(host, "\r\n") || strings.ContainsAny(port, "\r\n") || strings.ContainsAny(known, "\"\r\n") {
		t.Fatal("invalid SSH test configuration")
	}
	ssh, err := exec.LookPath("ssh.exe")
	if err != nil {
		t.Skip("Windows OpenSSH client unavailable")
	}
	args := []string{"-tt", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes", "-i", key, "-o", `UserKnownHostsFile="` + filepath.ToSlash(known) + `"`}
	if port != "" {
		args = append(args, "-p", port)
	}
	args = append(args, user+"@"+host)
	for i, arg := range args {
		args[i] = windows.EscapeArg(arg)
	}
	sshCommand := "Start-Process -NoNewWindow -Wait -FilePath " + psLiteral(ssh) + " -ArgumentList " + psLiteral(strings.Join(args, " "))
	m := newTestManager(t, Options{})
	s, err := m.Create(context.Background(), terminal.Config{}, "SSH")
	if err != nil {
		t.Fatal(err)
	}
	term, err := s.View()
	if err != nil {
		t.Fatal(err)
	}
	send := func(text string) {
		t.Helper()
		if err := s.Use(context.Background(), func(term *terminal.Terminal) error { return term.TypeText(context.Background(), text) }); err != nil {
			t.Fatal(err)
		}
	}
	send("function prompt {'P1-WIN-SSH> '}\n")
	waitSSHText(t, term, "P1-WIN-SSH>", true, 30*time.Second)
	send(sshCommand + "\n")
	deadline := time.Now().Add(20 * time.Second)
	connected := false
	for time.Now().Before(deadline) {
		lines := term.Screen()
		for i := len(lines) - 1; i >= 0; i-- {
			line := strings.TrimSpace(lines[i])
			if line != "" {
				connected = line != "P1-WIN-SSH>" && (strings.HasSuffix(line, "$") || strings.HasSuffix(line, "#"))
				break
			}
		}
		if connected {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !connected {
		screen := strings.Join(term.Screen(), "\n")
		t.Fatalf("SSH remote interactive prompt missing (windows_prompt=%t, host_key_rejected=%t, permission_denied=%t, connection_refused=%t, connection_closed=%t, timeout=%t)",
			strings.Contains(screen, "P1-WIN-SSH>"), strings.Contains(screen, "Host key verification failed"), strings.Contains(screen, "Permission denied"), strings.Contains(screen, "Connection refused"), strings.Contains(screen, "Connection closed"), strings.Contains(screen, "timed out"))
	}
	send("export PS1='P1-SSH> '\n")
	waitSSHText(t, term, "P1-SSH>", true, 20*time.Second)
	send("printf 'p1-ssh-%s\\n' \"$((6*7))\"\n")
	waitSSHText(t, term, "p1-ssh-42", false, 20*time.Second)
	send("exit\n")
	waitSSHText(t, term, "P1-WIN-SSH>", true, 20*time.Second)
	send("Write-Output ('p1-after-ssh-' + (2*2))\n")
	waitSSHText(t, term, "p1-after-ssh-4", false, 20*time.Second)
}
