package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestProductWSLVim(t *testing.T) {
	wsl, err := exec.LookPath("wsl.exe")
	if err != nil {
		t.Skip("WSL unavailable")
	}
	if err = exec.Command(wsl, "-e", "bash", "-lc", "command -v vim >/dev/null").Run(); err != nil {
		t.Skipf("WSL vim unavailable: %v", err)
	}
	exe := productExe(t)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Second)
	defer cancel()
	cmd := exec.Command(exe)
	cmd.Stderr = os.Stderr
	client := sdk.NewClient(&sdk.Implementation{Name: "p2-wsl", Version: "1"}, nil)
	cs, err := client.Connect(ctx, &sdk.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	call := func(name string, args map[string]any) string {
		t.Helper()
		r, e := cs.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: args})
		if e != nil || r.IsError {
			t.Fatalf("%s: result=%v err=%v", name, r, e)
		}
		var b strings.Builder
		for _, v := range r.Content {
			if c, ok := v.(*sdk.TextContent); ok {
				b.WriteString(c.Text)
			}
		}
		return b.String()
	}
	created := call("terminal_create", map[string]any{"cols": 120, "rows": 30})
	match := regexp.MustCompile(`Created session (\d+)`).FindStringSubmatch(created)
	if len(match) != 2 {
		t.Fatal(created)
	}
	var id int
	_, _ = fmt.Sscan(match[1], &id)
	send := func(value string) { call("terminal_type", map[string]any{"sessionId": id, "text": value}) }
	wait := func(pattern string) {
		t.Helper()
		out := call("terminal_wait", map[string]any{"sessionId": id, "pattern": pattern, "timeoutMs": 30000})
		if !strings.Contains(out, "matched") {
			t.Fatalf("pattern %q: %s", pattern, out)
		}
	}
	send("function prompt {'P2-WIN> '}\n")
	wait("^P2-WIN>$")
	send("wsl.exe -e bash --noprofile --norc -i\n")
	wait(`^bash-[0-9.]+[$#]$`)
	send("export PS1='P2-WSL> '\n")
	wait("^P2-WSL>$")
	send("printf 'p2-wsl-%s\\n' \"$((6*7))\"\n")
	wait("^p2-wsl-42$")
	send("vim -Nu NONE -U NONE -n -i NONE\n")
	deadline := time.Now().Add(30 * time.Second)
	for {
		out := call("terminal_read", map[string]any{"sessionId": id})
		if strings.Contains(out, "(alt buffer active)") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("vim alternate screen missing: %s", out)
		}
		time.Sleep(50 * time.Millisecond)
	}
	call("terminal_type", map[string]any{"sessionId": id, "text": "iP2-VIM-MARK"})
	wait("P2-VIM-MARK")
	call("terminal_press", map[string]any{"sessionId": id, "key": "Escape"})
	send(":q!\n")
	wait("^P2-WSL>$")
	out := call("terminal_read", map[string]any{"sessionId": id})
	if strings.Contains(out, "(alt buffer active)") {
		t.Fatal("vim did not restore primary screen")
	}
	send("exit\n")
	wait("^P2-WIN>$")
	send("Write-Output ('p2-after-wsl-' + (2*2))\n")
	wait("^p2-after-wsl-4$")
	call("terminal_destroy", map[string]any{"sessionId": id})
}
