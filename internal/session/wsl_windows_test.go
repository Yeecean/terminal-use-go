package session

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"terminal-use-go/internal/terminal"
)

func waitExact(t *testing.T, term *terminal.Terminal, want string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		for _, line := range term.Screen() {
			if strings.TrimSpace(line) == want {
				return
			}
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatalf("screen missing exact line %q: %q", want, term.Screen())
}

func waitLastExact(t *testing.T, term *terminal.Terminal, want string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		lines := term.Screen()
		for i := len(lines) - 1; i >= 0; i-- {
			if v := strings.TrimSpace(lines[i]); v != "" {
				if v == want {
					return
				}
				break
			}
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatalf("screen missing final prompt %q: %q", want, term.Screen())
}

func TestWindowsSessionWSLAndVim(t *testing.T) {
	wsl, err := exec.LookPath("wsl.exe")
	if err != nil {
		t.Skip("wsl.exe unavailable")
	}
	check := exec.Command(wsl, "-e", "bash", "-lc", "command -v vim >/dev/null")
	if err = check.Run(); err != nil {
		t.Skipf("WSL bash or vim unavailable: %v", err)
	}
	m := newTestManager(t, Options{})
	s, err := m.Create(context.Background(), terminal.Config{Cols: 120, Rows: 30}, "WSL and vim")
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
	send("function prompt {'P1-WIN> '}\n")
	waitLastExact(t, term, "P1-WIN>", 30*time.Second)
	send("wsl.exe -e bash --noprofile --norc -i\n")
	deadline := time.Now().Add(45 * time.Second)
	found := false
	for time.Now().Before(deadline) {
		for _, line := range term.Screen() {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "bash-") && (strings.HasSuffix(line, "$") || strings.HasSuffix(line, "#")) {
				found = true
				break
			}
		}
		if found {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !found {
		t.Fatalf("WSL shell prompt missing: %q", term.Screen())
	}
	send("export PS1='P1-WSL> '\n")
	waitLastExact(t, term, "P1-WSL>", 30*time.Second)
	send("uname -s; printf 'p1-wsl-%s\\n' \"$((6*7))\"\n")
	waitExact(t, term, "Linux", 30*time.Second)
	waitExact(t, term, "p1-wsl-42", 30*time.Second)
	send("vim -Nu NONE -U NONE -n -i NONE\n")
	deadline = time.Now().Add(30 * time.Second)
	found = false
	for time.Now().Before(deadline) {
		snap, e := term.Snapshot(0)
		if e != nil {
			t.Fatal(e)
		}
		if snap.IsAltScreen {
			found = true
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !found {
		t.Fatalf("vim did not enter alternate screen: %q", term.Screen())
	}
	if err = s.Use(context.Background(), func(term *terminal.Terminal) error { return term.Press(context.Background(), "Escape", 1) }); err != nil {
		t.Fatal(err)
	}
	send(":q!\n")
	deadline = time.Now().Add(30 * time.Second)
	found = false
	for time.Now().Before(deadline) {
		snap, e := term.Snapshot(0)
		if e != nil {
			t.Fatal(e)
		}
		if !snap.IsAltScreen {
			found = true
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !found {
		t.Fatal("vim did not restore primary screen")
	}
	waitLastExact(t, term, "P1-WSL>", 30*time.Second)
	send("exit\n")
	waitLastExact(t, term, "P1-WIN>", 30*time.Second)
	send("Write-Output ('p1-after-wsl-' + (2*2))\n")
	waitExact(t, term, "p1-after-wsl-4", 30*time.Second)
}
