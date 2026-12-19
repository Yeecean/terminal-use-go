package mcp

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"terminal-use-go/internal/terminal"
)

// HTTPTokenEnv names the single bearer token accepted by the HTTP transport.
const HTTPTokenEnv = terminal.AuthTokenEnv

// HTTPOptions configures the authenticated Streamable HTTP endpoint.
type HTTPOptions struct {
	Addr           string // bound listen address, e.g. 127.0.0.1:8765
	Token          string
	TrustedHosts   []string
	TrustedOrigins []string
	Logger         *slog.Logger
}

// HTTPHandler serves the MCP endpoint at /mcp behind bearer authentication,
// Host and Origin checks, a body limit and a concurrent request budget.
func (s *Server) HTTPHandler(opt HTTPOptions) (http.Handler, error) {
	if strings.TrimSpace(opt.Token) == "" {
		return nil, fmt.Errorf("%s must be set and non-blank for the HTTP transport", HTTPTokenEnv)
	}
	host, _, err := net.SplitHostPort(opt.Addr)
	if err != nil || host == "" {
		return nil, fmt.Errorf("invalid listen address %q", opt.Addr)
	}
	allowedHosts := map[string]bool{}
	for _, value := range append([]string{opt.Addr, host}, opt.TrustedHosts...) {
		if value = strings.ToLower(strings.TrimSpace(value)); value != "" {
			allowedHosts[value] = true
		}
	}
	origins := map[string]bool{}
	for _, value := range opt.TrustedOrigins {
		if value = strings.ToLower(strings.TrimSpace(value)); value != "" {
			origins[value] = true
		}
	}
	// The SDK's localhost protection rejects proxy Hosts; the allow-list above
	// replaces it for both loopback and explicitly trusted hosts.
	mcpHandler := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return s.MCP }, &sdk.StreamableHTTPOptions{Logger: opt.Logger, DisableLocalhostProtection: true})
	if opt.Logger != nil {
		s.MCP.AddReceivingMiddleware(toolLogging(opt.Logger))
	}
	budget := make(chan struct{}, 32)
	mux := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mcp" {
			http.NotFound(w, r)
			return
		}
		if !allowedHosts[strings.ToLower(r.Host)] {
			deny(w, opt.Logger, "host", http.StatusForbidden)
			return
		}
		if origin := strings.ToLower(r.Header.Get("Origin")); origin != "" && !origins[origin] {
			deny(w, opt.Logger, "origin", http.StatusForbidden)
			return
		}
		if r.Method == http.MethodPost {
			select {
			case budget <- struct{}{}:
				defer func() { <-budget }()
			default:
				deny(w, opt.Logger, "concurrency", http.StatusTooManyRequests)
				return
			}
		}
		mcpHandler.ServeHTTP(w, r)
	})
	return logging(opt.Logger, auth.RequireBearerToken(tokenVerifier(opt.Token), &auth.RequireBearerTokenOptions{AllowMissingExpiration: true})(mux)), nil
}

func tokenVerifier(expected string) auth.TokenVerifier {
	return func(_ context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
		if subtle.ConstantTimeCompare([]byte(token), []byte(expected)) != 1 {
			return nil, fmt.Errorf("bearer token rejected: %w", auth.ErrInvalidToken)
		}
		return &auth.TokenInfo{UserID: "terminal-use", Extra: map[string]any{}}, nil
	}
}

func deny(w http.ResponseWriter, logger *slog.Logger, reason string, status int) {
	if logger != nil {
		logger.Warn("http request rejected", "reason", reason, "status", status)
	}
	http.Error(w, "request rejected", status)
}

func logging(logger *slog.Logger, next http.Handler) http.Handler {
	if logger == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		recorder := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(recorder, r)
		status := recorder.status
		if status == 0 {
			status = http.StatusOK
		}
		logger.Info("http request", "method", r.Method, "path", r.URL.Path, "status", status, "duration_ms", time.Since(started).Milliseconds())
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *statusRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// toolLogging records tool name, session id, duration and outcome. Arguments
// and results are never logged.
func toolLogging(logger *slog.Logger) sdk.Middleware {
	return func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
			call, ok := req.(*sdk.CallToolRequest)
			if !ok {
				return next(ctx, method, req)
			}
			var args struct {
				SessionID int64 `json:"sessionId"`
			}
			_ = json.Unmarshal(call.Params.Arguments, &args)
			started := time.Now()
			result, err := next(ctx, method, req)
			outcome := "ok"
			if err != nil {
				outcome = "error"
			} else if toolResult, ok := result.(*sdk.CallToolResult); ok && toolResult.IsError {
				outcome = "tool_error"
			}
			logger.Info("tool call", "tool", call.Params.Name, "session_id", args.SessionID, "outcome", outcome, "duration_ms", time.Since(started).Milliseconds())
			return result, err
		}
	}
}
