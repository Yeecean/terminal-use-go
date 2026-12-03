package mcp

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"terminal-use-go/internal/attach"
	"terminal-use-go/internal/session"
	"terminal-use-go/internal/terminal"
)

const testToken = "test-token-0123456789"

func newProductServer(t *testing.T) *Server {
	t.Helper()
	manager, err := session.New(session.Options{})
	if err != nil {
		t.Fatal(err)
	}
	hub := attach.NewHub(manager)
	t.Cleanup(func() {
		hub.Close()
		_ = manager.Close()
	})
	server, err := New(manager, terminal.Config{Shell: "cmd.exe", Cols: 100, Rows: 30, Scrollback: 1000}, hub)
	if err != nil {
		t.Fatal(err)
	}
	return server
}

func startHTTP(t *testing.T, server *Server, token string, origins ...string) (*httptest.Server, string) {
	t.Helper()
	return startHTTPOptions(t, server, HTTPOptions{Token: token, TrustedOrigins: origins})
}

func startHTTPOptions(t *testing.T, server *Server, opt HTTPOptions) (*httptest.Server, string) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	opt.Addr = listener.Addr().String()
	handler, err := server.HTTPHandler(opt)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewUnstartedServer(handler)
	ts.Listener.Close()
	ts.Listener = listener
	ts.Start()
	t.Cleanup(ts.Close)
	return ts, ts.URL + "/mcp"
}

type bearerTransport struct{ token string }

func (b bearerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if b.token != "" {
		req.Header.Set("Authorization", "Bearer "+b.token)
	}
	return http.DefaultTransport.RoundTrip(req)
}

func TestHTTPRejectsUnauthorizedHostOriginAndOversizedBodies(t *testing.T) {
	server := newProductServer(t)
	if _, err := server.HTTPHandler(HTTPOptions{Addr: "127.0.0.1:8765", Token: "  "}); err == nil {
		t.Fatal("blank token accepted")
	}
	_, endpoint := startHTTP(t, server, testToken, "https://allowed.example")
	post := func(token, host, origin string, body io.Reader) int {
		req, err := http.NewRequest(http.MethodPost, endpoint, body)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if host != "" {
			req.Host = host
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	init := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`
	if code := post("", "", "", strings.NewReader(init)); code != http.StatusUnauthorized {
		t.Errorf("missing token: got %d", code)
	}
	if code := post("wrong", "", "", strings.NewReader(init)); code != http.StatusUnauthorized {
		t.Errorf("wrong token: got %d", code)
	}
	if code := post(testToken, "evil.example", "", strings.NewReader(init)); code != http.StatusForbidden {
		t.Errorf("bad host: got %d", code)
	}
	if code := post(testToken, "", "https://evil.example", strings.NewReader(init)); code != http.StatusForbidden {
		t.Errorf("bad origin: got %d", code)
	}
	if code := post(testToken, "", "https://allowed.example", strings.NewReader(init)); code != http.StatusOK {
		t.Errorf("allowed origin rejected: got %d", code)
	}
	big := bytes.NewReader(make([]byte, 5<<20))
	if code := post(testToken, "", "", big); code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized body: got %d want 413", code)
	}
	if code := post(testToken, "", "", struct{ io.Reader }{strings.NewReader(strings.Repeat(" ", 5<<20))}); code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized chunked body: got %d want 413", code)
	}
}

func TestHTTPClientSharesSessionsAcrossConnections(t *testing.T) {
	server := newProductServer(t)
	_, endpoint := startHTTP(t, server, testToken)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	connect := func() (*sdk.ClientSession, error) {
		client := sdk.NewClient(&sdk.Implementation{Name: "http-test", Version: "1"}, nil)
		return client.Connect(ctx, &sdk.StreamableClientTransport{Endpoint: endpoint, HTTPClient: &http.Client{Transport: bearerTransport{token: testToken}}}, nil)
	}
	cs, err := connect()
	if err != nil {
		t.Fatal(err)
	}
	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.Tools) != 13 {
		t.Fatalf("tool count %d", len(tools.Tools))
	}
	call := func(cs *sdk.ClientSession, name string, args map[string]any) *sdk.CallToolResult {
		result, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return result
	}
	textOf := func(result *sdk.CallToolResult) string {
		var b strings.Builder
		for _, content := range result.Content {
			if text, ok := content.(*sdk.TextContent); ok {
				b.WriteString(text.Text)
			}
		}
		return b.String()
	}
	created := textOf(call(cs, "terminal_create", map[string]any{"label": "http"}))
	if !strings.Contains(created, "Created session 1") {
		t.Fatalf("create: %s", created)
	}
	call(cs, "terminal_type", map[string]any{"sessionId": 1, "text": "set HTTP_MARK=kept\r\n"})
	read := textOf(call(cs, "terminal_read", map[string]any{"sessionId": 1}))
	if !strings.Contains(read, "Terminal: 100x30") {
		t.Fatalf("read: %s", read)
	}
	call(cs, "terminal_type", map[string]any{"sessionId": 1, "text": "echo p3-http-wait\r\n"})
	waited := textOf(call(cs, "terminal_wait", map[string]any{"sessionId": 1, "pattern": "^p3-http-wait$", "timeoutMs": 20000}))
	if !strings.Contains(waited, "matched") {
		t.Fatalf("wait over HTTP: %s", waited)
	}
	command := "echo p3-command-done"
	commandCreated := textOf(call(cs, "terminal_create", map[string]any{"command": command}))
	if !strings.Contains(commandCreated, "Created session 2") {
		t.Fatalf("command create: %s", commandCreated)
	}
	commandWaited := textOf(call(cs, "terminal_wait", map[string]any{"sessionId": 2, "timeoutMs": 20000}))
	if !strings.Contains(commandWaited, "p3-command-done") || !strings.Contains(commandWaited, "exited") {
		t.Fatalf("command wait: %s", commandWaited)
	}
	call(cs, "terminal_destroy", map[string]any{"sessionId": 2})
	shot := call(cs, "terminal_screenshot", map[string]any{"sessionId": 1})
	if len(shot.Content) < 2 {
		t.Fatalf("screenshot content: %d", len(shot.Content))
	}
	image, ok := shot.Content[1].(*sdk.ImageContent)
	if !ok || image.MIMEType != "image/png" || !bytes.HasPrefix([]byte(image.Data), []byte("\x89PNG")) {
		t.Fatal("screenshot is not a PNG image")
	}
	unknown := call(cs, "terminal_read", map[string]any{"sessionId": 999})
	if !unknown.IsError || !strings.Contains(textOf(unknown), "Unknown sessionId 999") {
		t.Fatalf("unknown session: error=%t %s", unknown.IsError, textOf(unknown))
	}
	if err := cs.Close(); err != nil {
		t.Fatal(err)
	}
	cs2, err := connect()
	if err != nil {
		t.Fatal(err)
	}
	defer cs2.Close()
	call(cs2, "terminal_type", map[string]any{"sessionId": 1, "text": "echo %HTTP_MARK%\r\n"})
	deadline := time.Now().Add(20 * time.Second)
	for {
		out := textOf(call(cs2, "terminal_read", map[string]any{"sessionId": 1}))
		if strings.Contains(out, "kept") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("environment lost across connections: %s", out)
		}
		time.Sleep(100 * time.Millisecond)
	}
	call(cs2, "terminal_destroy", map[string]any{"sessionId": 1})
}

func TestHTTPTrustedHostAccepted(t *testing.T) {
	server := newProductServer(t)
	_, endpoint := startHTTPOptions(t, server, HTTPOptions{Token: testToken, TrustedHosts: []string{"proxy.example"}})
	init := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`
	req, err := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(init))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Host = "proxy.example"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("trusted host rejected: %d", resp.StatusCode)
	}
}
