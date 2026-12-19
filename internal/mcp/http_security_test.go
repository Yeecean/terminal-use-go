package mcp

import (
	"bytes"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"terminal-use-go/internal/attach"
	"terminal-use-go/internal/session"
	"terminal-use-go/internal/terminal"
)

const linuxHTTPTestToken = "linux-http-security-token"

func TestHTTPAuthorizationAndRequestBoundaries(t *testing.T) {
	manager, err := session.New(session.Options{})
	if err != nil {
		t.Fatal(err)
	}
	hub := attach.NewHub(manager)
	t.Cleanup(func() {
		hub.Close()
		_ = manager.Close()
	})
	server, err := New(manager, terminal.Config{Cols: 100, Rows: 30, Scrollback: 1000}, hub)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	handler, err := server.HTTPHandler(HTTPOptions{
		Addr:         listener.Addr().String(),
		Token:        linuxHTTPTestToken,
		TrustedHosts: []string{"proxy.example"},
		Logger:       slog.New(slog.NewTextHandler(&logs, nil)),
	})
	if err != nil {
		_ = listener.Close()
		t.Fatal(err)
	}
	ts := httptest.NewUnstartedServer(handler)
	ts.Listener.Close()
	ts.Listener = listener
	ts.Start()
	t.Cleanup(ts.Close)
	endpoint := ts.URL + "/mcp"

	post := func(token, host, origin string, body io.Reader) int {
		t.Helper()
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
	initBody := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`
	tests := []struct {
		name string
		code int
	}{
		{"missing token", post("", "", "", strings.NewReader(initBody))},
		{"wrong token", post("wrong", "", "", strings.NewReader(initBody))},
		{"wrong host", post(linuxHTTPTestToken, "evil.example", "", strings.NewReader(initBody))},
		{"wrong origin", post(linuxHTTPTestToken, "", "https://evil.example", strings.NewReader(initBody))},
		{"accepted host", post(linuxHTTPTestToken, "proxy.example", "", strings.NewReader(initBody))},
		{"oversized body", post(linuxHTTPTestToken, "", "", bytes.NewReader(make([]byte, 5<<20)))},
	}
	want := []int{
		http.StatusUnauthorized,
		http.StatusUnauthorized,
		http.StatusForbidden,
		http.StatusForbidden,
		http.StatusOK,
		http.StatusRequestEntityTooLarge,
	}
	for i, tc := range tests {
		if tc.code != want[i] {
			t.Errorf("%s: status = %d, want %d", tc.name, tc.code, want[i])
		}
	}
	if strings.Contains(logs.String(), linuxHTTPTestToken) {
		t.Fatalf("HTTP logs leaked the bearer token")
	}
}
