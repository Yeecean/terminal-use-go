package mcp

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"terminal-use-go/internal/attach"
	"terminal-use-go/internal/session"
	sshpkg "terminal-use-go/internal/ssh"
	"terminal-use-go/internal/terminal"
)

//go:embed tools_ssh.json
var sshToolJSON []byte

type sshHostResult struct {
	Alias    string `json:"alias"`
	Target   string `json:"target"`
	Port     int    `json:"port"`
	AuthType string `json:"authType"`
}
type sshHostsResult struct {
	Hosts []sshHostResult `json:"hosts"`
}
type sshConnectArgs struct {
	Host      string `json:"host"`
	Reuse     *bool  `json:"reuse"`
	Label     string `json:"label"`
	TimeoutMs *int   `json:"timeoutMs"`
}
type sshConnectResult struct {
	SessionID  int    `json:"sessionId,omitempty"`
	Host       string `json:"host"`
	Status     string `json:"status"`
	Reused     bool   `json:"reused"`
	Blocked    bool   `json:"blocked"`
	Attach     string `json:"attach,omitempty"`
	ErrorCode  string `json:"errorCode,omitempty"`
	Diagnostic string `json:"diagnostic,omitempty"`
}
type sshListArgs struct{}
type sshSessionResult struct {
	SessionID int    `json:"sessionId"`
	Host      string `json:"host"`
	Status    string `json:"status"`
	Attach    string `json:"attach,omitempty"`
}
type sshListResult struct {
	Sessions []sshSessionResult `json:"sessions"`
}
type sshDisconnectArgs struct {
	SessionID int `json:"sessionId"`
}
type sshDisconnectResult struct {
	SessionID  int    `json:"sessionId"`
	Status     string `json:"status"`
	Blocked    bool   `json:"blocked"`
	ErrorCode  string `json:"errorCode,omitempty"`
	Diagnostic string `json:"diagnostic,omitempty"`
}

type sshEntry struct {
	alias string
	id    int
}
type sshServer struct {
	mu                     sync.Mutex
	manager                *session.Manager
	hub                    *attach.Hub
	config                 *sshpkg.Config
	launcher               *sshpkg.Launcher
	credentials            *sshpkg.CredentialProvider
	executable             string
	helperExecutable       string
	cols, rows, scrollback int
	theme                  string
	entries                map[int]sshEntry
	byAlias                map[string]int
}

func registerSSH[In, Out any](s *Server, tool *sdk.Tool, handler sdk.ToolHandlerFor[In, Out]) {
	sdk.AddTool(s.MCP, tool, func(ctx context.Context, req *sdk.CallToolRequest, args In) (*sdk.CallToolResult, Out, error) {
		result, out, err := handler(ctx, req, args)
		if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			return nil, out, fmt.Errorf("Error in %s: %w", tool.Name, err)
		}
		return result, out, err
	})
}

// ConfigureSSH loads the managed JSON configuration and appends exactly the
// four SSH tools. openConfigPath is a separate administrator-owned OpenSSH
// config used only for ssh_config_alias hosts.
func ConfigureSSH(s *Server, path, openConfigPath string, credentialPaths ...string) error {
	if s == nil {
		return errors.New("MCP server is required")
	}
	if path == "" {
		if openConfigPath != "" {
			return errors.New("--ssh-open-config requires --ssh-config")
		}
		return nil
	}
	if openConfigPath != "" {
		if !filepath.IsAbs(openConfigPath) {
			return errors.New("--ssh-open-config must be an absolute path")
		}
		managedPath, managedErr := filepath.Abs(path)
		if managedErr == nil && managedPath == openConfigPath {
			return errors.New("--ssh-open-config must point to an OpenSSH config, not --ssh-config JSON")
		}
	}
	cfg, err := sshpkg.LoadConfig(path)
	if err != nil {
		return err
	}
	needsOpenSSH := false
	for _, host := range cfg.Hosts {
		if host.Auth.Type != "password" {
			needsOpenSSH = true
			break
		}
	}
	for _, host := range cfg.Hosts {
		if host.SSHConfigAlias == "" {
			continue
		}
		if openConfigPath == "" {
			return errors.New("ssh_config_alias hosts require --ssh-open-config")
		}
		if host.Auth.Type == "password" {
			return errors.New("ssh_config_alias hosts require key, agent, or interactive auth")
		}
	}
	exe, helperExecutable := "", ""
	var launcher *sshpkg.Launcher
	if needsOpenSSH {
		exe, err = exec.LookPath("ssh")
		if err != nil {
			return fmt.Errorf("find OpenSSH client: %w", err)
		}
		exe, err = filepath.Abs(exe)
		if err != nil {
			return fmt.Errorf("resolve OpenSSH client: %w", err)
		}
		helperExecutable, err = sshpkg.HelperExecutable()
		if err != nil {
			return fmt.Errorf("resolve terminal-use askpass helper: %w", err)
		}
		launcher, err = sshpkg.NewLauncher(exe, openConfigPath)
		if err != nil {
			return err
		}
	}
	var provider *sshpkg.CredentialProvider
	needsCredentials := false
	for _, host := range cfg.Hosts {
		if host.Auth.Type == "password" && host.Auth.Automatic {
			needsCredentials = true
			break
		}
	}
	credentialPath := ""
	if len(credentialPaths) > 1 {
		return errors.New("only one ssh credentials path is allowed")
	}
	if len(credentialPaths) == 1 {
		credentialPath = credentialPaths[0]
	}
	if needsCredentials && credentialPath == "" {
		return errors.New("automatic password hosts require --ssh-credentials")
	}
	if credentialPath != "" {
		credentials, loadErr := sshpkg.LoadCredentials(credentialPath)
		if loadErr != nil {
			return loadErr
		}
		provider, err = sshpkg.NewCredentialProvider(credentials)
		if err != nil {
			return err
		}
	}
	t := make(map[string]*sdk.Tool)
	var tools []*sdk.Tool
	if err := json.Unmarshal(sshToolJSON, &tools); err != nil {
		return err
	}
	for _, tool := range tools {
		t[tool.Name] = tool
	}
	if exe == "" {
		exe = defaultExecutableName()
	}
	state := &sshServer{manager: s.sessions, hub: s.attach, config: cfg, launcher: launcher, credentials: provider, executable: exe, helperExecutable: helperExecutable, cols: s.defaults.Cols, rows: s.defaults.Rows, scrollback: s.defaults.Scrollback, theme: s.defaults.Theme, entries: map[int]sshEntry{}, byAlias: map[string]int{}}
	for _, name := range []string{"ssh_hosts", "ssh_connect", "ssh_list", "ssh_disconnect"} {
		if t[name] == nil {
			return fmt.Errorf("missing SSH tool schema %q", name)
		}
	}
	s.tools["ssh_hosts"] = t["ssh_hosts"]
	registerSSH(s, t["ssh_hosts"], state.hosts)
	s.tools["ssh_connect"] = t["ssh_connect"]
	registerSSH(s, t["ssh_connect"], state.connect)
	s.tools["ssh_list"] = t["ssh_list"]
	registerSSH(s, t["ssh_list"], state.list)
	s.tools["ssh_disconnect"] = t["ssh_disconnect"]
	registerSSH(s, t["ssh_disconnect"], state.disconnect)
	return nil
}

func (s *sshServer) hosts(context.Context, *sdk.CallToolRequest, struct{}) (*sdk.CallToolResult, sshHostsResult, error) {
	out := sshHostsResult{Hosts: make([]sshHostResult, 0, len(s.config.Hosts))}
	aliases := make([]string, 0, len(s.config.Hosts))
	for alias := range s.config.Hosts {
		aliases = append(aliases, alias)
	}
	sort.Strings(aliases)
	for _, alias := range aliases {
		h := s.config.Hosts[alias]
		target := "configured alias"
		if h.Hostname != "" {
			target = h.Hostname
		}
		out.Hosts = append(out.Hosts, sshHostResult{Alias: alias, Target: target, Port: h.Port, AuthType: h.Auth.Type})
	}
	return nil, out, nil
}

func (s *sshServer) connect(ctx context.Context, _ *sdk.CallToolRequest, a sshConnectArgs) (*sdk.CallToolResult, sshConnectResult, error) {
	reuse := a.Reuse == nil || *a.Reuse
	host, ok := s.config.Hosts[a.Host]
	if !ok {
		return nil, sshConnectResult{Host: a.Host, Status: "failed", Blocked: true, ErrorCode: "unknown_host", Diagnostic: "host is not configured"}, nil
	}
	if host.Auth.Type == "password" && !host.Auth.Automatic {
		return nil, sshConnectResult{Host: a.Host, Status: "failed", Blocked: true, ErrorCode: "unsupported_auth", Diagnostic: "password authentication must be automatic or interactive"}, nil
	}
	s.mu.Lock()
	s.reconcileLocked()
	if reuse {
		if id, ok := s.byAlias[a.Host]; ok {
			s.mu.Unlock()
			if id == -1 {
				return nil, sshConnectResult{Host: a.Host, Status: "connecting", Reused: true, Diagnostic: "an SSH connection for this host is already being started"}, nil
			}
			return nil, s.connectResult(id, a.Host, true), nil
		}
	}
	// Holding this lock makes reuse=true a single flight for this server.
	if reuse {
		s.byAlias[a.Host] = -1
	}
	s.mu.Unlock()
	if reuse {
		defer func() {
			s.mu.Lock()
			if s.byAlias[a.Host] == -1 {
				delete(s.byAlias, a.Host)
			}
			s.mu.Unlock()
		}()
	}
	connectCtx := ctx
	if a.TimeoutMs != nil {
		d := time.Duration(*a.TimeoutMs) * time.Millisecond
		if d > 0 {
			var cancel context.CancelFunc
			connectCtx, cancel = context.WithTimeout(ctx, d)
			defer cancel()
		}
	}
	var spec terminal.ProcessSpec
	create := session.ManagedCreate{Label: a.Label, Kind: session.KindManagedSSH, Restart: session.RestartNever, Identity: session.ManagedIdentity{Alias: a.Host, Host: host.Hostname, AuthType: host.Auth.Type}}
	if host.Auth.Type == "password" {
		if s.credentials == nil {
			return nil, sshConnectResult{Host: a.Host, Status: "failed", Blocked: true, ErrorCode: "missing_credentials", Diagnostic: "automatic password credentials are unavailable"}, nil
		}
		password, lookupErr := s.credentials.PasswordFor(host, func(sshpkg.Host) bool { return true })
		if lookupErr != nil {
			return nil, sshConnectResult{Host: a.Host, Status: "failed", Blocked: true, ErrorCode: "missing_credentials", Diagnostic: "automatic password credentials are unavailable"}, nil
		}
		create.Start = s.passwordStart(host, password)
		create.Ready = func(context.Context, *terminal.Terminal) error { return nil }
	} else {
		var err error
		spec, err = s.launchSpec(host)
		if err != nil {
			code := string(sshpkg.KindOf(err))
			if code == "" {
				code = "blocked"
			}
			return nil, sshConnectResult{Host: a.Host, Status: "failed", Blocked: true, ErrorCode: code, Diagnostic: "blocked: SSH launch validation failed"}, nil
		}
		create.Process = spec
	}
	sess, err := s.manager.CreateManaged(connectCtx, create)
	if err != nil {
		code, diagnostic := sshFailureClassification(err)
		return nil, sshConnectResult{Host: a.Host, Status: "failed", Blocked: false, ErrorCode: code, Diagnostic: diagnostic}, nil
	}
	path, err := s.hub.Start(sess.ID())
	if err != nil {
		_ = s.manager.Destroy(sess.ID())
		return nil, sshConnectResult{Host: a.Host, Status: "failed", Blocked: false, ErrorCode: "attach_failed", Diagnostic: "SSH attach endpoint could not be started"}, nil
	}
	s.mu.Lock()
	s.entries[sess.ID()] = sshEntry{alias: a.Host, id: sess.ID()}
	if reuse {
		s.byAlias[a.Host] = sess.ID()
	}
	s.mu.Unlock()
	status := "connecting"
	diagnostic := "authentication/connection completion is not asserted; use the attach command and existing terminal tools"
	if host.Auth.Type == "password" {
		status = "connected"
		diagnostic = "Go SSH reported successful password authentication; server_alive_* probes use SSH global requests"
	}
	return nil, sshConnectResult{SessionID: sess.ID(), Host: a.Host, Status: status, Reused: false, Attach: humanAttachNotice(s.executable, sess.ID(), path), Diagnostic: diagnostic}, nil
}

func (s *sshServer) launchSpec(h sshpkg.Host) (terminal.ProcessSpec, error) {
	mode := sshpkg.AuthMode(h.Auth.Type)
	auth := sshpkg.AuthSpec{Mode: mode}
	if mode == sshpkg.AuthKey {
		auth.IdentityFile = h.Auth.IdentityFile
	}
	if mode == sshpkg.AuthAgent {
		auth.AgentSocket = os.Getenv("SSH_AUTH_SOCK")
		if auth.AgentSocket == "" {
			return terminal.ProcessSpec{}, errors.New("SSH agent is unavailable")
		}
	}
	if mode == sshpkg.AuthPassword {
		auth.PasswordAskpass = true
	}
	target := sshpkg.Target{Hostname: h.Hostname, Username: h.Username, Port: h.Port}
	if h.SSHConfigAlias != "" {
		target = sshpkg.Target{Alias: h.SSHConfigAlias}
	}
	args, err := s.launcher.BuildArgs(sshpkg.LaunchSpec{
		Target: target, Auth: auth, KnownHostsFile: h.KnownHostsFile,
		ServerAliveIntervalSeconds: h.ServerAliveIntervalSeconds,
		ServerAliveCountMax:        h.ServerAliveCountMax,
		ServerAliveConfigured:      true,
	})
	if err != nil {
		return terminal.ProcessSpec{}, err
	}
	return terminal.ProcessSpec{Executable: s.executable, Args: args, Cols: s.cols, Rows: s.rows, Scrollback: s.scrollback, Theme: s.theme, Interactive: true}, nil
}

func (s *sshServer) passwordStart(host sshpkg.Host, password string) func(context.Context) (*terminal.Terminal, func() error, error) {
	return func(ctx context.Context) (*terminal.Terminal, func() error, error) {
		connectCtx, cancel := context.WithTimeout(ctx, time.Duration(host.AuthTimeoutSeconds)*time.Second)
		defer cancel()
		term, err := sshpkg.StartPasswordClient(connectCtx, sshpkg.PasswordClientOptions{
			Hostname: host.Hostname, Port: host.Port, Username: host.Username, Password: password,
			KnownHostsFile: host.KnownHostsFile, Timeout: time.Duration(host.ConnectTimeoutSeconds) * time.Second,
			ServerAliveIntervalSeconds: host.ServerAliveIntervalSeconds,
			ServerAliveCountMax:        host.ServerAliveCountMax,
			Cols:                       s.cols, Rows: s.rows, Scrollback: s.scrollback, Theme: s.theme,
		})
		return term, nil, err
	}
}

func waitSSHAuthentication(ctx context.Context, term *terminal.Terminal) error {
	for {
		for _, line := range term.Screen() {
			if strings.Contains(line, "Authenticated to ") && strings.Contains(line, "using \"password\"") {
				return nil
			}
			if strings.Contains(line, "Host key verification failed") {
				return &sshReadyError{code: "host_key_rejected", diagnostic: "SSH host key was not accepted"}
			}
			if strings.Contains(line, "Permission denied") || strings.Contains(line, "Too many authentication failures") {
				return &sshReadyError{code: "authentication_failed", diagnostic: "SSH authentication failed"}
			}
		}
		select {
		case <-term.Done():
			return &sshReadyError{code: "authentication_failed", diagnostic: "SSH authentication failed"}
		case <-ctx.Done():
			return ctx.Err()
		case <-term.Activity():
		}
	}
}

type sshReadyError struct {
	code       string
	diagnostic string
}

func (e *sshReadyError) Error() string { return e.diagnostic }

func sshFailureClassification(err error) (string, string) {
	if errors.Is(err, sshpkg.ErrPasswordHostKeyRejected) {
		return "host_key_rejected", "SSH host key was not accepted"
	}
	if errors.Is(err, sshpkg.ErrPasswordAuthentication) {
		return "authentication_failed", "SSH password authentication failed"
	}
	var readyErr *sshReadyError
	if errors.As(err, &readyErr) {
		return readyErr.code, readyErr.diagnostic
	}
	return "launch_failed", "SSH session could not be started"
}

func (s *sshServer) connectResult(id int, alias string, reused bool) sshConnectResult {
	for _, d := range s.manager.List() {
		if d.ID == id {
			result := sshConnectResult{SessionID: id, Host: alias, Status: sshStatus(d.State), Reused: reused, Diagnostic: "existing managed SSH session"}
			if path, ok := s.hub.Path(id); ok {
				result.Attach = humanAttachNotice(s.executable, id, path)
			}
			return result
		}
	}
	return sshConnectResult{Host: alias, Status: "failed", Blocked: false, ErrorCode: "session_gone", Diagnostic: "managed SSH session is no longer available"}
}
func sshStatus(state session.State) string {
	if state == session.StateDisconnected {
		return "disconnected"
	}
	if state == session.StateConnecting {
		return "connecting"
	}
	if state == session.StateConnected {
		return "connected"
	}
	return "unknown"
}
func (s *sshServer) reconcileLocked() {
	live := map[int]session.Descriptor{}
	for _, d := range s.manager.List() {
		live[d.ID] = d
	}
	for id, e := range s.entries {
		if d, ok := live[id]; !ok {
			delete(s.entries, id)
			if s.byAlias[e.alias] == id {
				delete(s.byAlias, e.alias)
			}
		} else if d.State == session.StateDisconnected {
			// A disconnected managed session remains listable until it is
			// destroyed, but it is never a valid reuse target.
			if s.byAlias[e.alias] == id {
				delete(s.byAlias, e.alias)
			}
		}
	}
}
func (s *sshServer) list(context.Context, *sdk.CallToolRequest, sshListArgs) (*sdk.CallToolResult, sshListResult, error) {
	s.mu.Lock()
	s.reconcileLocked()
	entries := make([]sshEntry, 0, len(s.entries))
	for _, e := range s.entries {
		entries = append(entries, e)
	}
	s.mu.Unlock()
	sort.Slice(entries, func(i, j int) bool { return entries[i].id < entries[j].id })
	out := sshListResult{Sessions: make([]sshSessionResult, 0, len(entries))}
	for _, e := range entries {
		r := s.connectResult(e.id, e.alias, false)
		out.Sessions = append(out.Sessions, sshSessionResult{SessionID: e.id, Host: e.alias, Status: r.Status, Attach: r.Attach})
	}
	return nil, out, nil
}
func (s *sshServer) disconnect(_ context.Context, _ *sdk.CallToolRequest, a sshDisconnectArgs) (*sdk.CallToolResult, sshDisconnectResult, error) {
	s.mu.Lock()
	_, ok := s.entries[a.SessionID]
	s.mu.Unlock()
	if !ok {
		return nil, sshDisconnectResult{SessionID: a.SessionID, Status: "failed", Blocked: true, ErrorCode: "not_managed", Diagnostic: "session is not a managed SSH session"}, nil
	}
	err := s.manager.Destroy(a.SessionID)
	s.hub.Remove(a.SessionID)
	s.mu.Lock()
	e := s.entries[a.SessionID]
	delete(s.entries, a.SessionID)
	if e.alias != "" && s.byAlias[e.alias] == a.SessionID {
		delete(s.byAlias, e.alias)
	}
	s.mu.Unlock()
	if err != nil && !errors.Is(err, session.ErrUnknown) {
		return nil, sshDisconnectResult{SessionID: a.SessionID, Status: "failed", ErrorCode: "disconnect_failed", Diagnostic: "managed SSH session could not be destroyed"}, nil
	}
	return nil, sshDisconnectResult{SessionID: a.SessionID, Status: "disconnected"}, nil
}
