package main

import (
	"bufio"
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"terminal-use-go/internal/app"
	"terminal-use-go/internal/attach"
	product "terminal-use-go/internal/mcp"
	"terminal-use-go/internal/session"
	"terminal-use-go/internal/terminal"
)

func buildProduct(t *testing.T) string {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "program files", "terminal-use.exe")
	if err := os.MkdirAll(filepath.Dir(exe), 0700); err != nil {
		t.Fatal(err)
	}
	args := []string{"build", "-o", exe, "."}
	cgo := "0"
	if os.Getenv("P2_TEST_RACE_EXE") == "1" {
		args = []string{"build", "-race", "-o", exe, "."}
		cgo = "1"
	}
	build := exec.Command("go", args...)
	build.Env = append(os.Environ(), "CGO_ENABLED="+cgo)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v: %s", err, out)
	}
	return exe
}

type tokenTransport struct{ token string }

func (t tokenTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req.Header.Set("Authorization", "Bearer "+t.token)
	return http.DefaultTransport.RoundTrip(req)
}

func TestHTTPTransport(t *testing.T) {
	exe := os.Getenv("PRODUCT_RELEASE_DIR")
	if exe != "" {
		exe = filepath.Join(exe, "terminal-use.exe")
	} else {
		exe = buildProduct(t)
	}
	withoutToken := exec.Command(exe, "--transport", "http", "--listen", "127.0.0.1:0")
	withoutToken.Env = append(os.Environ(), product.HTTPTokenEnv+"=")
	var stderr strings.Builder
	withoutToken.Stderr = &stderr
	if err := withoutToken.Run(); err == nil {
		t.Fatal("HTTP mode started without a token")
	}
	if !strings.Contains(stderr.String(), product.HTTPTokenEnv) {
		t.Fatalf("missing token diagnostic: %q", stderr.String())
	}

	const token = "http-test-token"
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.Command(exe, "--transport", "http", "--listen", "127.0.0.1:0")
	cmd.Env = append(os.Environ(), product.HTTPTokenEnv+"="+token)
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})
	var endpoint string
	scanner := bufio.NewScanner(stderrPipe)
	for scanner.Scan() {
		if match := regexp.MustCompile(`listening.*addr=(\S+)`).FindStringSubmatch(scanner.Text()); match != nil {
			endpoint = "http://" + match[1] + "/mcp"
			break
		}
	}
	if endpoint == "" {
		t.Fatal("HTTP mode did not report its address")
	}
	client := sdk.NewClient(&sdk.Implementation{Name: "p3-http", Version: "1"}, nil)
	cs, err := client.Connect(ctx, &sdk.StreamableClientTransport{Endpoint: endpoint, HTTPClient: &http.Client{Transport: tokenTransport{token: token}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	created, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: "terminal_create", Arguments: map[string]any{"label": "http"}})
	if err != nil || created.IsError {
		t.Fatalf("create over HTTP: %v %+v", err, created)
	}
	read, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: "terminal_read", Arguments: map[string]any{"sessionId": 1}})
	if err != nil || read.IsError {
		t.Fatalf("read over HTTP: %v", err)
	}
	if text := read.Content[0].(*sdk.TextContent).Text; !strings.Contains(text, "Terminal: 120x30") {
		t.Fatalf("read text: %s", text)
	}
	if _, err = cs.CallTool(ctx, &sdk.CallToolParams{Name: "terminal_destroy", Arguments: map[string]any{"sessionId": 1}}); err != nil {
		t.Fatal(err)
	}
	if unauthorized, err := http.Post(endpoint, "application/json", strings.NewReader("{}")); err != nil {
		t.Fatal(err)
	} else {
		_ = unauthorized.Body.Close()
		if unauthorized.StatusCode != http.StatusUnauthorized {
			t.Fatalf("unauthenticated POST: %d", unauthorized.StatusCode)
		}
	}
}

func TestHTTPStopClosesSessions(t *testing.T) {
	manager, err := session.New(session.Options{})
	if err != nil {
		t.Fatal(err)
	}
	hub := attach.NewHub(manager)
	server, err := product.New(manager, terminal.Config{Shell: "cmd.exe", Cols: 100, Rows: 30, Scrollback: 1000}, hub)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(product.HTTPTokenEnv, "http-test-token")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	_ = listener.Close()
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan error, 1)
	go func() { stopped <- app.ServeHTTP(ctx, server, addr, nil, nil) }()
	deadline := time.Now().Add(10 * time.Second)
	for {
		conn, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("HTTP server did not start")
		}
		time.Sleep(20 * time.Millisecond)
	}
	clientCtx, clientCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer clientCancel()
	client := sdk.NewClient(&sdk.Implementation{Name: "p3-stop", Version: "1"}, nil)
	cs, err := client.Connect(clientCtx, &sdk.StreamableClientTransport{Endpoint: "http://" + addr + "/mcp", HTTPClient: &http.Client{Transport: tokenTransport{token: "http-test-token"}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	if _, err = cs.CallTool(clientCtx, &sdk.CallToolParams{Name: "terminal_create", Arguments: map[string]any{}}); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-stopped:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			t.Fatalf("stop: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("HTTP service did not stop with an open client")
	}
	var closeErr error
	hub.Close()
	closeErr = manager.Close()
	if closeErr != nil {
		t.Fatal(closeErr)
	}
	if live := manager.List(); len(live) != 0 {
		t.Fatalf("sessions survived stop: %+v", live)
	}
}

func TestHTTPSharedSessionKeepAlive(t *testing.T) {
	exe := productExe(t)
	const token = "http-shared-token"
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.Command(exe, "--transport", "http", "--listen", "127.0.0.1:0")
	cmd.Env = append(os.Environ(), product.HTTPTokenEnv+"="+token)
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})
	var endpoint string
	scanner := bufio.NewScanner(stderrPipe)
	for scanner.Scan() {
		if match := regexp.MustCompile(`listening.*addr=(\S+)`).FindStringSubmatch(scanner.Text()); match != nil {
			endpoint = "http://" + match[1] + "/mcp"
			break
		}
	}
	if endpoint == "" {
		t.Fatal("HTTP mode did not report its address")
	}
	connect := func(name string) *sdk.ClientSession {
		t.Helper()
		client := sdk.NewClient(&sdk.Implementation{Name: name, Version: "1"}, nil)
		cs, e := client.Connect(ctx, &sdk.StreamableClientTransport{
			Endpoint:   endpoint,
			HTTPClient: &http.Client{Transport: tokenTransport{token: token}},
		}, nil)
		if e != nil {
			t.Fatalf("%s connect: %v", name, e)
		}
		return cs
	}
	callText := func(cs *sdk.ClientSession, name string, args map[string]any) string {
		t.Helper()
		res, e := cs.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: args})
		if e != nil || res.IsError {
			t.Fatalf("%s failed: err=%v res=%+v", name, e, res)
		}
		var b strings.Builder
		for _, c := range res.Content {
			if tc, ok := c.(*sdk.TextContent); ok {
				b.WriteString(tc.Text)
			}
		}
		return b.String()
	}

	csA := connect("http-client-a")
	created := callText(csA, "terminal_create", map[string]any{"label": "http-shared"})
	match := regexp.MustCompile(`Created session (\d+)`).FindStringSubmatch(created)
	if len(match) != 2 {
		_ = csA.Close()
		t.Fatalf("create output missing session id: %s", created)
	}
	id, err := strconv.Atoi(match[1])
	if err != nil {
		_ = csA.Close()
		t.Fatal(err)
	}
	callText(csA, "terminal_type", map[string]any{"sessionId": id, "text": "$winShared = 40\n"})
	if err = csA.Close(); err != nil {
		t.Fatalf("client A close: %v", err)
	}

	csB := connect("http-client-b")
	defer csB.Close()
	listed := callText(csB, "terminal_list", map[string]any{})
	if !strings.Contains(listed, "http-shared") || !strings.Contains(listed, `\\.\pipe\terminal-use-`) {
		t.Fatalf("client B terminal_list missing shared session or attach pipe: %s", listed)
	}
	callText(csB, "terminal_type", map[string]any{"sessionId": id, "text": "Write-Output ('win-http-shared-' + ($winShared + 2))\n"})
	waited := callText(csB, "terminal_wait", map[string]any{"sessionId": id, "pattern": "^win-http-shared-42$", "timeoutMs": 15000})
	if !strings.Contains(waited, "matched") {
		t.Fatalf("client B did not observe shared session state: %s", waited)
	}
	callText(csB, "terminal_destroy", map[string]any{"sessionId": id})
	afterDestroy := callText(csB, "terminal_list", map[string]any{})
	if !strings.Contains(afterDestroy, "No sessions") {
		t.Fatalf("sessions remained after destroy: %s", afterDestroy)
	}
}
