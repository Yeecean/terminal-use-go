package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/sys/windows"
)

func TestProductNestedSSH(t *testing.T) {
	names := []string{"P2_SSH_HOST", "P2_SSH_USER", "P2_SSH_PORT1", "P2_SSH_PORT2", "P2_SSH_WIN_KEY", "P2_SSH_WIN_KNOWN", "P2_SSH_LINUX_KEY", "P2_SSH_LINUX_KNOWN"}
	vals := make(map[string]string, len(names))
	for _, name := range names {
		vals[name] = os.Getenv(name)
		if vals[name] == "" {
			t.Skip("two authorized SSH endpoints and test credentials required")
		}
	}
	host, user, p1, p2 := vals[names[0]], vals[names[1]], vals[names[2]], vals[names[3]]
	if strings.ContainsAny(host+user+p1+p2, "\r\n'\"") || strings.HasPrefix(user, "-") || strings.Contains(user, "@") {
		t.Fatal("invalid SSH fixture configuration")
	}
	ssh, err := exec.LookPath("ssh.exe")
	if err != nil {
		t.Skip("Windows OpenSSH client unavailable")
	}
	exe := productExe(t)
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	cmd := exec.Command(exe)
	cmd.Stderr = os.Stderr
	client := sdk.NewClient(&sdk.Implementation{Name: "p2-nested-ssh", Version: "1"}, nil)
	cs, err := client.Connect(ctx, &sdk.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	call := func(name string, params map[string]any) string {
		t.Helper()
		res, e := cs.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: params})
		if e != nil || res.IsError {
			t.Fatalf("%s failed (protocol=%v toolError=%t)", name, e, res != nil && res.IsError)
		}
		var b strings.Builder
		for _, v := range res.Content {
			if c, ok := v.(*sdk.TextContent); ok {
				b.WriteString(c.Text)
			}
		}
		return b.String()
	}
	created := call("terminal_create", map[string]any{"cols": 120, "rows": 30})
	match := regexp.MustCompile(`Created session (\d+)`).FindStringSubmatch(created)
	if len(match) != 2 {
		t.Fatal("create missing session id")
	}
	var id int
	_, _ = fmt.Sscan(match[1], &id)
	send := func(value string) { call("terminal_type", map[string]any{"sessionId": id, "text": value}) }
	wait := func(pattern string) {
		t.Helper()
		out := call("terminal_wait", map[string]any{"sessionId": id, "pattern": pattern, "timeoutMs": 30000})
		if !strings.Contains(out, "matched") {
			t.Fatalf("SSH wait failed for %q (host_key_rejected=%t denied=%t refused=%t closed=%t timeout=%t)", pattern, strings.Contains(out, "Host key verification failed"), strings.Contains(out, "Permission denied"), strings.Contains(out, "Connection refused"), strings.Contains(out, "Connection closed"), strings.Contains(out, "Timed out"))
		}
	}
	waitLast := func(want string) {
		t.Helper()
		deadline := time.Now().Add(30 * time.Second)
		for {
			out := call("terminal_read", map[string]any{"sessionId": id, "cursor": false})
			_, rest, ok := strings.Cut(out, "\n---\n")
			if ok {
				body, _, _ := strings.Cut(rest, "\n---")
				lines := strings.Split(body, "\n")
				for i := len(lines) - 1; i >= 0; i-- {
					line := strings.TrimSpace(lines[i])
					if line != "" {
						if line == want {
							return
						}
						break
					}
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("SSH final prompt missing: %q (host_key_rejected=%t denied=%t refused=%t closed=%t)", want, strings.Contains(out, "Host key verification failed"), strings.Contains(out, "Permission denied"), strings.Contains(out, "Connection refused"), strings.Contains(out, "Connection closed"))
			}
			time.Sleep(30 * time.Millisecond)
		}
	}
	send("function prompt {'P2-WIN-SSH> '}\n")
	wait("^P2-WIN-SSH>$")
	sshArgs := []string{"-tt", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes", "-i", vals["P2_SSH_WIN_KEY"], "-o", `UserKnownHostsFile="` + filepath.ToSlash(vals["P2_SSH_WIN_KNOWN"]) + `"`, "-p", p1, user + "@" + host, "bash --noprofile --norc -i"}
	for i, arg := range sshArgs {
		sshArgs[i] = windows.EscapeArg(arg)
	}
	psQuote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "''") + "'" }
	send("Start-Process -NoNewWindow -Wait -FilePath " + psQuote(ssh) + " -ArgumentList " + psQuote(strings.Join(sshArgs, " ")) + "\n")
	wait(`^bash-[0-9.]+[$#]$`)
	send("export P2_LAYER=first; export PS1='P2-SSH1> '\n")
	waitLast("P2-SSH1>")
	send("printf 'p2-ssh-one-%s\\n' \"$((6*7))\"\n")
	wait("^p2-ssh-one-42$")
	shQuote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'" }
	nested := "ssh -tt -o BatchMode=yes -o StrictHostKeyChecking=yes -o UserKnownHostsFile=" + shQuote(vals["P2_SSH_LINUX_KNOWN"]) + " -i " + shQuote(vals["P2_SSH_LINUX_KEY"]) + " -p " + shQuote(p2) + " " + shQuote(user+"@"+host) + " " + shQuote("env PS1='P2-SSH2> ' bash --noprofile --norc -i") + "\n"
	send(nested)
	waitLast("P2-SSH2>")
	send("export P2_LAYER=second\n")
	send("printf 'p2-ssh-two-%s\\n' \"$((7*8))\"\n")
	wait("^p2-ssh-two-56$")
	call("terminal_resize", map[string]any{"sessionId": id, "cols": 90, "rows": 20})
	send("printf 'p2-ssh-size-%s\\n' \"$(stty size | tr ' ' x)\"\n")
	wait("^p2-ssh-size-20x90$")
	send("exit\n")
	waitLast("P2-SSH1>")
	send("printf 'p2-return-one-%s\\n' \"$P2_LAYER\"\n")
	wait("^p2-return-one-first$")
	send("exit\n")
	waitLast("P2-WIN-SSH>")
	send("Write-Output ('p2-after-ssh-' + (2*2))\n")
	wait("^p2-after-ssh-4$")
	call("terminal_destroy", map[string]any{"sessionId": id})
}
