package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/sys/unix"
	"terminal-use-go/internal/attach"
	product "terminal-use-go/internal/mcp"
)

var (
	linuxProductOnce sync.Once
	linuxProductDir  string
	linuxProductPath string
	linuxProductErr  error
)

func TestMain(m *testing.M) {
	code := m.Run()
	if linuxProductDir != "" {
		_ = os.RemoveAll(linuxProductDir)
	}
	os.Exit(code)
}

func linuxProduct(t *testing.T) string {
	t.Helper()
	linuxProductOnce.Do(func() {
		dir, err := os.MkdirTemp("", "terminal-use-linux-test-")
		if err != nil {
			linuxProductErr = err
			return
		}
		linuxProductDir = dir
		linuxProductPath = filepath.Join(dir, "terminal-use")
		build := exec.Command("go", "build", "-o", linuxProductPath, ".")
		build.Env = append(os.Environ(), "CGO_ENABLED=0")
		if out, err := build.CombinedOutput(); err != nil {
			linuxProductErr = fmt.Errorf("go build: %w: %s", err, out)
		}
	})
	if linuxProductErr != nil {
		t.Fatal(linuxProductErr)
	}
	return linuxProductPath
}

func copyLinuxProduct(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile(linuxProduct(t))
	if err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "terminal-use")
	if err = os.WriteFile(exe, data, 0755); err != nil {
		t.Fatal(err)
	}
	return exe
}

func linuxEnv(base []string, values map[string]string) []string {
	env := make([]string, 0, len(base)+len(values))
	for _, entry := range base {
		key, _, _ := strings.Cut(entry, "=")
		if _, replaced := values[key]; !replaced {
			env = append(env, entry)
		}
	}
	for key, value := range values {
		env = append(env, key+"="+value)
	}
	return env
}

func linuxResultText(result *sdk.CallToolResult) string {
	var b strings.Builder
	for _, content := range result.Content {
		if text, ok := content.(*sdk.TextContent); ok {
			b.WriteString(text.Text)
		}
	}
	return b.String()
}

func hasLinuxLine(screen, want string) bool {
	for _, line := range strings.Split(screen, "\n") {
		if strings.TrimSpace(line) == want {
			return true
		}
	}
	return false
}

func waitFileMissing(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, err := os.Lstat(path)
		if os.IsNotExist(err) {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		if time.Now().After(deadline) {
			t.Fatalf("path still exists: %s", path)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestLinuxCLIStdioAndAttach(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "program files")
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	exe := copyLinuxProduct(t, dir)

	missingSkills := exec.Command(exe, "skills-dir")
	missingSkills.Dir = t.TempDir()
	if out, err := missingSkills.Output(); err == nil || len(out) != 0 {
		t.Fatalf("missing bundled skill: err=%v stdout=%q", err, out)
	}
	if err = os.CopyFS(filepath.Join(dir, "skills"), os.DirFS(filepath.Join(root, "skills"))); err != nil {
		t.Fatal(err)
	}
	skillsCmd := exec.Command(exe, "skills-dir")
	skillsCmd.Dir = t.TempDir()
	skillsOut, err := skillsCmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.TrimSpace(string(skillsOut)), filepath.Join(dir, "skills"); got != want {
		t.Fatalf("skills-dir = %q, want %q", got, want)
	}
	help, err := exec.Command(exe, "--help").CombinedOutput()
	if err != nil {
		t.Fatalf("--help: %v: %s", err, help)
	}
	helpText := string(help)
	if !strings.Contains(helpText, "default $SHELL, /bin/bash, or /bin/sh") || strings.Contains(helpText, "powershell.exe") {
		t.Fatalf("unexpected Linux shell help: %s", helpText)
	}
	if !strings.Contains(helpText, "-keep-alive") || !strings.Contains(helpText, "(default true)") {
		t.Fatalf("keep-alive flag missing or not enabled by default: %s", helpText)
	}
	disabled, err := exec.Command(exe, "--keep-alive=false", "--version").Output()
	if err != nil || strings.TrimSpace(string(disabled)) != product.Version {
		t.Fatalf("--keep-alive=false parse: err=%v output=%q", err, disabled)
	}
	attachHelp, err := exec.Command(exe, "attach", "--help").CombinedOutput()
	if err != nil || !strings.Contains(string(attachHelp), "Press Ctrl+] to detach.") {
		t.Fatalf("attach --help: err=%v output=%s", err, attachHelp)
	}
	missingAttach, err := exec.Command(exe, "attach", "987654").CombinedOutput()
	if err == nil || !strings.Contains(string(missingAttach), "no running attach socket for session 987654") {
		t.Fatalf("missing attach: err=%v output=%s", err, missingAttach)
	}

	cwd := filepath.Join(t.TempDir(), "working dir")
	if err = os.MkdirAll(cwd, 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	serverCmd := exec.Command(exe, "--cwd", cwd, "--cols", "80", "--rows", "24")
	serverCmd.Env = linuxEnv(os.Environ(), map[string]string{"SHELL": "/bin/bash", "TERM": "xterm-256color"})
	var serverStderr bytes.Buffer
	serverCmd.Stderr = &serverStderr
	client := sdk.NewClient(&sdk.Implementation{Name: "linux-integration", Version: "1"}, nil)
	cs, err := client.Connect(ctx, &sdk.CommandTransport{Command: serverCmd}, nil)
	if err != nil {
		t.Fatalf("connect stdio: %v: %s", err, serverStderr.String())
	}

	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(root, "tests/testdata/upstream/v0.2.1/tools-list.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		ToolsList struct {
			Tools []map[string]any `json:"tools"`
		} `json:"toolsList"`
	}
	if err = json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	wantTools := make(map[string]map[string]any, len(fixture.ToolsList.Tools))
	for _, tool := range fixture.ToolsList.Tools {
		if name, ok := tool["name"].(string); ok {
			wantTools[name] = tool
		}
	}
	if len(tools.Tools) != 13 || len(wantTools) != 13 {
		t.Fatalf("tool count = %d, fixture = %d", len(tools.Tools), len(wantTools))
	}
	for _, tool := range tools.Tools {
		data, marshalErr := json.Marshal(tool)
		if marshalErr != nil {
			t.Fatal(marshalErr)
		}
		var got map[string]any
		if err = json.Unmarshal(data, &got); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"inputSchema", "annotations"} {
			if !reflect.DeepEqual(got[key], wantTools[tool.Name][key]) {
				t.Errorf("%s %s differs from upstream", tool.Name, key)
			}
		}
	}

	call := func(name string, args map[string]any) (*sdk.CallToolResult, string) {
		t.Helper()
		result, callErr := cs.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: args})
		if callErr != nil {
			t.Fatalf("%s protocol error: %v", name, callErr)
		}
		return result, linuxResultText(result)
	}
	send := func(sessionID int, text string) {
		t.Helper()
		result, output := call("terminal_type", map[string]any{"sessionId": sessionID, "text": text})
		if result.IsError {
			t.Fatalf("terminal_type failed: %s", output)
		}
	}
	waitPattern := func(sessionID int, pattern string) string {
		t.Helper()
		result, output := call("terminal_wait", map[string]any{"sessionId": sessionID, "pattern": pattern, "timeoutMs": 20000})
		if result.IsError || !strings.Contains(output, "matched") {
			t.Fatalf("pattern %q did not match: %s", pattern, output)
		}
		return output
	}

	if result, output := call("terminal_list", map[string]any{}); result.IsError || !strings.Contains(output, "No sessions") {
		t.Fatalf("initial list: %s", output)
	}
	createdResult, created := call("terminal_create", map[string]any{"label": "linux", "cols": 80, "rows": 24})
	if createdResult.IsError {
		t.Fatalf("create failed: %s", created)
	}
	sessionMatch := regexp.MustCompile(`Created session (\d+)`).FindStringSubmatch(created)
	if len(sessionMatch) != 2 {
		t.Fatalf("create response: %s", created)
	}
	sessionID, _ := strconv.Atoi(sessionMatch[1])
	if !strings.Contains(created, "cwd="+cwd) {
		t.Fatalf("configured cwd missing: %s", created)
	}
	if !strings.Contains(created, "run in a POSIX shell:") || strings.Contains(created, "PowerShell") {
		t.Fatalf("Linux attach notice is not POSIX: %s", created)
	}
	paths, err := attach.FindPipes(sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 1 {
		t.Fatalf("attach paths = %v", paths)
	}
	socketPath := paths[0]
	socketInfo, err := os.Lstat(socketPath)
	if err != nil {
		t.Fatal(err)
	}
	if socketInfo.Mode()&os.ModeSocket == 0 || socketInfo.Mode().Perm() != 0600 {
		t.Fatalf("socket mode = %v", socketInfo.Mode())
	}
	dirInfo, err := os.Lstat(filepath.Dir(socketPath))
	if err != nil {
		t.Fatal(err)
	}
	if dirInfo.Mode().Perm() != 0700 {
		t.Fatalf("socket directory mode = %v", dirInfo.Mode().Perm())
	}
	quotedSocket := "'" + strings.ReplaceAll(socketPath, "'", `'\''`) + "'"
	if !strings.Contains(created, "--socket "+quotedSocket) {
		t.Fatalf("created notice did not quote socket path %s: %s", quotedSocket, created)
	}

	send(sessionID, "printf 'linux-smoke-%s\\n' \"$((6*7))\"\n")
	waitPattern(sessionID, "^linux-smoke-42$")
	_, screen := call("terminal_read", map[string]any{"sessionId": sessionID, "cursor": false})
	if !hasLinuxLine(screen, "linux-smoke-42") {
		t.Fatalf("smoke output missing: %s", screen)
	}
	send(sessionID, "printf 'linux-cwd-%s\\n' \"$PWD\"\n")
	waitPattern(sessionID, "^linux-cwd-"+regexp.QuoteMeta(cwd)+"$")
	send(sessionID, "LINUX_SMOKE=kept\n")

	_, resized := call("terminal_resize", map[string]any{"sessionId": sessionID, "cols": 90, "rows": 22})
	if !strings.Contains(resized, "90x22") {
		t.Fatalf("resize response: %s", resized)
	}
	shotResult, _ := call("terminal_screenshot", map[string]any{"sessionId": sessionID})
	if len(shotResult.Content) < 2 {
		t.Fatalf("screenshot content = %d", len(shotResult.Content))
	}
	image, ok := shotResult.Content[1].(*sdk.ImageContent)
	if !ok || image.MIMEType != "image/png" {
		t.Fatal("screenshot did not return PNG")
	}
	if _, err = png.Decode(bytes.NewReader(image.Data)); err != nil {
		t.Fatalf("invalid screenshot PNG: %v", err)
	}

	softResult, soft := call("terminal_reset", map[string]any{"sessionId": sessionID})
	if softResult.IsError || !strings.Contains(soft, "Soft reset") {
		t.Fatalf("soft reset: %s", soft)
	}
	send(sessionID, "printf 'linux-soft-%s\\n' \"$LINUX_SMOKE\"\n")
	waitPattern(sessionID, "^linux-soft-kept$")
	hardResult, hard := call("terminal_reset", map[string]any{"sessionId": sessionID, "hardReset": true})
	if hardResult.IsError || !strings.Contains(hard, "90x22") {
		t.Fatalf("hard reset: %s", hard)
	}
	send(sessionID, "printf 'linux-hard-%s\\n' \"${LINUX_SMOKE-unset}\"\n")
	waitPattern(sessionID, "^linux-hard-unset$")

	runAttach := func(args ...string) (string, string, error) {
		t.Helper()
		attachCtx, attachCancel := context.WithTimeout(ctx, 20*time.Second)
		defer attachCancel()
		command := exec.CommandContext(attachCtx, exe, append([]string{"attach"}, args...)...)
		command.Stdin = strings.NewReader("printf 'linux-attach-%s\\n' \"$((40+2))\"\n\x1d")
		var stdout, stderr bytes.Buffer
		command.Stdout = &stdout
		command.Stderr = &stderr
		runErr := command.Run()
		if attachCtx.Err() != nil {
			t.Fatalf("attach %v timed out: %s", args, stderr.String())
		}
		return stdout.String(), stderr.String(), runErr
	}
	_, attachErr, err := runAttach(strconv.Itoa(sessionID), "--socket", socketPath)
	if err != nil || !strings.Contains(attachErr, "attached to session") || !strings.Contains(attachErr, "detached.") {
		t.Fatalf("explicit attach: err=%v stderr=%s", err, attachErr)
	}
	waitPattern(sessionID, "^linux-attach-42$")

	detachOnly := exec.CommandContext(ctx, exe, "attach", strconv.Itoa(sessionID))
	detachOnly.Stdin = strings.NewReader("\x1d")
	var reconnectStderr bytes.Buffer
	detachOnly.Stderr = &reconnectStderr
	if err = detachOnly.Run(); err != nil || !strings.Contains(reconnectStderr.String(), "detached.") {
		t.Fatalf("reconnect attach: err=%v stderr=%s", err, reconnectStderr.String())
	}

	destroyResult, destroyed := call("terminal_destroy", map[string]any{"sessionId": sessionID})
	if destroyResult.IsError || !strings.Contains(destroyed, "Destroyed session") {
		t.Fatalf("destroy live session: %s", destroyed)
	}
	waitFileMissing(t, socketPath)

	command := `printf 'linux-command-%s\n' "$((6*7))"; exit 3`
	commandResult, commandCreated := call("terminal_create", map[string]any{"command": command, "cwd": cwd})
	if commandResult.IsError {
		t.Fatalf("command create: %s", commandCreated)
	}
	commandMatch := regexp.MustCompile(`Created session (\d+)`).FindStringSubmatch(commandCreated)
	if len(commandMatch) != 2 {
		t.Fatalf("command create response: %s", commandCreated)
	}
	commandID, _ := strconv.Atoi(commandMatch[1])
	commandWait, waitText := call("terminal_wait", map[string]any{"sessionId": commandID, "timeoutMs": 20000})
	if commandWait.IsError || !strings.Contains(waitText, "exit code 3") {
		t.Fatalf("command wait: %s", waitText)
	}
	_, commandScreen := call("terminal_read", map[string]any{"sessionId": commandID, "cursor": false})
	if !hasLinuxLine(commandScreen, "linux-command-42") {
		t.Fatalf("command output missing: %s", commandScreen)
	}
	exitedInput, exitedText := call("terminal_type", map[string]any{"sessionId": commandID, "text": "ignored\n"})
	if !exitedInput.IsError || !strings.Contains(exitedText, "exited") {
		t.Fatalf("input to exited command: %s", exitedText)
	}
	exitedShot, _ := call("terminal_screenshot", map[string]any{"sessionId": commandID})
	if len(exitedShot.Content) < 2 {
		t.Fatal("exited command screenshot missing")
	}
	rerunResult, rerunText := call("terminal_reset", map[string]any{"sessionId": commandID, "hardReset": true})
	if rerunResult.IsError || !strings.Contains(rerunText, "Hard reset") {
		t.Fatalf("command hard reset: %s", rerunText)
	}
	_, rerunWait := call("terminal_wait", map[string]any{"sessionId": commandID, "timeoutMs": 20000})
	if !strings.Contains(rerunWait, "exit code 3") {
		t.Fatalf("rerun command wait: %s", rerunWait)
	}
	call("terminal_destroy", map[string]any{"sessionId": commandID})

	unknownResult, unknownText := call("terminal_read", map[string]any{"sessionId": sessionID})
	if !unknownResult.IsError || !strings.Contains(unknownText, "Unknown sessionId") {
		t.Fatalf("unknown session after destroy: %s", unknownText)
	}
	if err = cs.Close(); err != nil {
		t.Fatalf("close stdio client: %v", err)
	}
	if serverCmd.ProcessState == nil || serverCmd.ProcessState.ExitCode() != 0 {
		t.Fatalf("stdio server exit: %v stderr=%s", serverCmd.ProcessState, serverStderr.String())
	}
}

type lineCollector struct {
	mu      sync.Mutex
	pending []byte
	lines   chan string
}

func (c *lineCollector) Write(data []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pending = append(c.pending, data...)
	for {
		index := bytes.IndexByte(c.pending, '\n')
		if index < 0 {
			break
		}
		line := strings.TrimSpace(string(c.pending[:index]))
		c.pending = c.pending[index+1:]
		if line != "" {
			c.lines <- line
		}
	}
	return len(data), nil
}

func openLinuxPTY(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("/dev/ptmx unavailable: %v", err)
	}
	if err = unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		_ = master.Close()
		t.Fatalf("unlock pty: %v", err)
	}
	number, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	if err != nil {
		_ = master.Close()
		t.Fatalf("pty number: %v", err)
	}
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		_ = master.Close()
		t.Skipf("pty slave unavailable: %v", err)
	}
	t.Cleanup(func() {
		_ = slave.Close()
		_ = master.Close()
	})
	return master, slave
}

func TestLinuxStdioSIGTERMUnblocksTTYInput(t *testing.T) {
	master, slave := openLinuxPTY(t)
	collector := &lineCollector{lines: make(chan string, 16)}
	var stderr bytes.Buffer
	cmd := exec.Command(linuxProduct(t))
	cmd.Stdin = slave
	cmd.Stdout = collector
	cmd.Stderr = &stderr
	cmd.Env = linuxEnv(os.Environ(), map[string]string{"TERM": "xterm-256color"})
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := slave.Close(); err != nil {
		t.Fatal(err)
	}
	initRequest := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"sigterm-test","version":"1"}}}` + "\n"
	if _, err := io.WriteString(master, initRequest); err != nil {
		t.Fatal(err)
	}
	select {
	case line := <-collector.lines:
		if !strings.Contains(line, `"result"`) {
			t.Fatalf("unexpected initialize response: %s", line)
		}
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("server did not initialize: %s", stderr.String())
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	select {
	case err := <-waited:
		if err != nil {
			t.Fatalf("SIGTERM shutdown failed: %v: %s", err, stderr.String())
		}
	case <-time.After(5 * time.Second):
		_ = cmd.Process.Kill()
		<-waited
		t.Fatal("stdio server did not exit after SIGTERM with a blocked TTY read")
	}
}

func TestLinuxStdioSIGTERMWithInflightWait(t *testing.T) {
	cmd := exec.Command(linuxProduct(t))
	cmd.Env = linuxEnv(os.Environ(), map[string]string{
		"SHELL": "/bin/sh",
		"TERM":  "xterm-256color",
	})
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	var waitErr error
	t.Cleanup(func() {
		select {
		case <-done:
			return
		default:
		}
		_ = cmd.Process.Kill()
		<-done
	})
	go func() {
		waitErr = cmd.Wait()
		close(done)
	}()
	reader := bufio.NewReader(stdout)
	send := func(line string) {
		t.Helper()
		if _, writeErr := io.WriteString(stdin, line+"\n"); writeErr != nil {
			t.Fatalf("write request: %v; stderr=%s", writeErr, stderr.String())
		}
	}
	readResponse := func() string {
		t.Helper()
		line, readErr := reader.ReadString('\n')
		if readErr != nil {
			t.Fatalf("read response: %v; stderr=%s", readErr, stderr.String())
		}
		return line
	}
	send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"sigterm-wait","version":"1"}}}`)
	if line := readResponse(); !strings.Contains(line, `"result"`) {
		t.Fatalf("initialize response: %s", line)
	}
	send(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"terminal_create","arguments":{"shell":"/bin/sh"}}}`)
	if line := readResponse(); !strings.Contains(line, "Created session 1") {
		t.Fatalf("create response: %s", line)
	}
	send(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"terminal_wait","arguments":{"sessionId":1,"pattern":"SIGTERM-WAIT-NEVER-MATCHES","timeoutMs":600000}}}`)
	time.Sleep(250 * time.Millisecond)
	if err = cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
		if waitErr != nil {
			t.Fatalf("server exit after SIGTERM: %v; stderr=%s", waitErr, stderr.String())
		}
	case <-time.After(5 * time.Second):
		_ = cmd.Process.Kill()
		<-done
		t.Fatal("stdio server did not exit after SIGTERM with an in-flight wait")
	}
	_ = stdin.Close()
}

type linuxBearerTransport struct {
	token string
}

func (b linuxBearerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(req)
}

func TestLinuxHTTPAndTokenFiltering(t *testing.T) {
	exe := linuxProduct(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	missingToken := exec.Command(exe, "--transport", "http", "--listen", "127.0.0.1:0")
	missingToken.Env = linuxEnv(os.Environ(), map[string]string{product.HTTPTokenEnv: ""})
	var missingStderr bytes.Buffer
	missingToken.Stderr = &missingStderr
	if err := missingToken.Run(); err == nil || !strings.Contains(missingStderr.String(), product.HTTPTokenEnv) {
		t.Fatalf("HTTP without token: err=%v stderr=%s", err, missingStderr.String())
	}

	token := strings.Join([]string{"linux", "http", "e2e", "token", "20261219"}, "-")
	cmd := exec.Command(exe, "--transport", "http", "--listen", "127.0.0.1:0")
	cmd.Env = linuxEnv(os.Environ(), map[string]string{
		product.HTTPTokenEnv: token,
		"SHELL":              "/bin/bash",
		"TERM":               "xterm-256color",
	})
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	killed := false
	t.Cleanup(func() {
		if !killed {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
		}
	})

	endpointCh := make(chan string, 1)
	scanDone := make(chan struct{})
	var logs strings.Builder
	go func() {
		defer close(scanDone)
		scanner := bufio.NewScanner(stderrPipe)
		for scanner.Scan() {
			line := scanner.Text()
			logs.WriteString(line)
			logs.WriteByte('\n')
			if match := regexp.MustCompile(`listening.*addr=(\S+)`).FindStringSubmatch(line); match != nil {
				select {
				case endpointCh <- "http://" + match[1] + "/mcp":
				default:
				}
			}
		}
	}()
	var endpoint string
	select {
	case endpoint = <-endpointCh:
	case <-scanDone:
		t.Fatalf("HTTP server exited before reporting endpoint: %s", logs.String())
	case <-time.After(15 * time.Second):
		_ = cmd.Process.Kill()
		<-scanDone
		_ = cmd.Wait()
		t.Fatal("HTTP server did not report its endpoint")
	}

	unauthorizedReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	unauthorizedReq.Header.Set("Content-Type", "application/json")
	unauthorizedReq.Header.Set("Accept", "application/json, text/event-stream")
	unauthorizedResp, err := http.DefaultClient.Do(unauthorizedReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = unauthorizedResp.Body.Close()
	if unauthorizedResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated POST status = %d", unauthorizedResp.StatusCode)
	}

	client := sdk.NewClient(&sdk.Implementation{Name: "linux-http-integration", Version: "1"}, nil)
	cs, err := client.Connect(ctx, &sdk.StreamableClientTransport{
		Endpoint:   endpoint,
		HTTPClient: &http.Client{Transport: linuxBearerTransport{token: token}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	tools, err := cs.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 13 {
		t.Fatalf("HTTP tools: list=%v err=%v", tools, err)
	}
	call := func(name string, args map[string]any) (*sdk.CallToolResult, string) {
		t.Helper()
		result, callErr := cs.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: args})
		if callErr != nil {
			t.Fatalf("%s HTTP protocol error: %v", name, callErr)
		}
		return result, linuxResultText(result)
	}
	createdResult, created := call("terminal_create", map[string]any{"label": "http"})
	if createdResult.IsError {
		t.Fatalf("HTTP create: %s", created)
	}
	sessionMatch := regexp.MustCompile(`Created session (\d+)`).FindStringSubmatch(created)
	if len(sessionMatch) != 2 {
		t.Fatalf("HTTP create response: %s", created)
	}
	sessionID, _ := strconv.Atoi(sessionMatch[1])
	if result, output := call("terminal_type", map[string]any{"sessionId": sessionID, "text": "printf 'linux-token-%s\\n' \"${TERMINAL_USE_HTTP_TOKEN-unset}\"\n"}); result.IsError {
		t.Fatalf("HTTP token probe input: %s", output)
	}
	waitResult, waited := call("terminal_wait", map[string]any{"sessionId": sessionID, "pattern": "^linux-token-unset$", "timeoutMs": 20000})
	if waitResult.IsError || !strings.Contains(waited, "matched") || strings.Contains(waited, token) {
		t.Fatalf("HTTP token probe: %s", waited)
	}
	call("terminal_destroy", map[string]any{"sessionId": sessionID})
	if err = cs.Close(); err != nil {
		t.Fatal(err)
	}

	if err = cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case <-scanDone:
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		<-scanDone
		_ = cmd.Wait()
		t.Fatal("HTTP server did not close stderr after SIGTERM")
	}
	if err = cmd.Wait(); err != nil {
		t.Fatalf("HTTP server exit: %v: %s", err, logs.String())
	}
	killed = true
	if strings.Contains(logs.String(), token) {
		t.Fatalf("HTTP logs leaked bearer token: %s", logs.String())
	}
}
