// Package ssh contains the bounded OpenSSH launch boundary used by managed SSH
// sessions. It deliberately has no password or shell-command interface.
package ssh

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"unicode"
)

const (
	DefaultPort             = 22
	ConnectTimeoutSeconds   = 20
	ServerAliveIntervalSecs = 30
	ServerAliveCountMax     = 3

	AuthKey         AuthMode = "key"
	AuthAgent       AuthMode = "agent"
	AuthInteractive AuthMode = "interactive"
	AuthPassword    AuthMode = "password"
)

// AuthMode is the deliberately small set of authentication launch modes.
type AuthMode string

// ErrorKind is a stable, non-sensitive classification for launcher failures.
type ErrorKind string

const (
	ErrorInvalidExecutable  ErrorKind = "invalid_executable"
	ErrorInvalidConfig      ErrorKind = "invalid_config"
	ErrorInvalidTarget      ErrorKind = "invalid_target"
	ErrorInvalidHost        ErrorKind = "invalid_host"
	ErrorInvalidAlias       ErrorKind = "invalid_alias"
	ErrorInvalidUsername    ErrorKind = "invalid_username"
	ErrorInvalidPort        ErrorKind = "invalid_port"
	ErrorInvalidKnownHosts  ErrorKind = "invalid_known_hosts"
	ErrorInvalidIdentity    ErrorKind = "invalid_identity"
	ErrorInvalidAgent       ErrorKind = "invalid_agent"
	ErrorInvalidServerAlive ErrorKind = "invalid_server_alive"
	ErrorUnsupportedAuth    ErrorKind = "unsupported_auth"
	ErrorPasswordForbidden  ErrorKind = "password_forbidden"
)

// Error reports a launcher validation error without echoing the rejected
// value. Field is intentionally limited to a fixed schema field name.
type Error struct {
	Kind  ErrorKind
	Field string
}

func (e *Error) Error() string {
	if e == nil {
		return "ssh launcher error"
	}
	if e.Field == "" {
		return "ssh launcher: " + string(e.Kind)
	}
	return "ssh launcher: " + string(e.Kind) + " (" + e.Field + ")"
}

// Is lets callers use errors.Is with a category sentinel while retaining the
// concrete field in errors.As.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && e != nil && t != nil && e.Kind == t.Kind
}

var (
	ErrInvalidExecutable  = &Error{Kind: ErrorInvalidExecutable}
	ErrInvalidConfig      = &Error{Kind: ErrorInvalidConfig}
	ErrInvalidTarget      = &Error{Kind: ErrorInvalidTarget}
	ErrInvalidHost        = &Error{Kind: ErrorInvalidHost}
	ErrInvalidAlias       = &Error{Kind: ErrorInvalidAlias}
	ErrInvalidUsername    = &Error{Kind: ErrorInvalidUsername}
	ErrInvalidPort        = &Error{Kind: ErrorInvalidPort}
	ErrInvalidKnownHosts  = &Error{Kind: ErrorInvalidKnownHosts}
	ErrInvalidIdentity    = &Error{Kind: ErrorInvalidIdentity}
	ErrInvalidAgent       = &Error{Kind: ErrorInvalidAgent}
	ErrInvalidServerAlive = &Error{Kind: ErrorInvalidServerAlive}
	ErrUnsupportedAuth    = &Error{Kind: ErrorUnsupportedAuth}
	ErrPasswordForbidden  = &Error{Kind: ErrorPasswordForbidden}
)

// KindOf returns the stable category of an error, or an empty category for an
// error from outside this package.
func KindOf(err error) ErrorKind {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return ""
}

// Target selects either a direct host or an administrator-defined OpenSSH
// alias. Direct targets require Hostname and Username. Alias targets cannot
// carry explicit host, port, or user fields.
type Target struct {
	Alias    string
	Hostname string
	// Host is accepted as a short spelling for Hostname. Supplying both is
	// allowed only when they are identical.
	Host     string
	Port     int
	Username string
}

// AuthSpec selects one of the non-password launch modes. Password mode is
// represented only so callers receive a classified rejection; no password
// field exists and no secret can be encoded in argv or Env.
type AuthSpec struct {
	Mode         AuthMode
	IdentityFile string
	AgentSocket  string
	// PasswordAskpass authorizes the fixed broker/helper mode. It carries no
	// password and cannot be set by an MCP request.
	PasswordAskpass bool
}

// LaunchSpec contains only non-secret, administrator-validated launch data.
type LaunchSpec struct {
	Target         Target
	Auth           AuthSpec
	KnownHostsFile string
	// Zero disables probes or the disconnect threshold according to the
	// OpenSSH option semantics. Set ServerAliveConfigured when supplying these
	// values. If it is false, the launcher keeps the historical defaults 30/3.
	ServerAliveIntervalSeconds int
	ServerAliveCountMax        int
	ServerAliveConfigured      bool
}

// Launcher owns the one fixed OpenSSH executable and, for alias mode, the one
// trusted OpenSSH config file. It never invokes a shell and never consults
// PATH during Build.
type Launcher struct {
	executable string
	configFile string
}

// NewLauncher fixes an absolute OpenSSH executable path. The optional config
// path is used only for alias targets and is also required to be absolute.
func NewLauncher(executable string, trustedConfigFile ...string) (*Launcher, error) {
	if !validAbsolutePath(executable) {
		return nil, &Error{Kind: ErrorInvalidExecutable, Field: "executable"}
	}
	if len(trustedConfigFile) > 1 {
		return nil, &Error{Kind: ErrorInvalidConfig, Field: "config_file"}
	}
	config := ""
	if len(trustedConfigFile) == 1 {
		if trustedConfigFile[0] != "" && !validAbsolutePath(trustedConfigFile[0]) {
			return nil, &Error{Kind: ErrorInvalidConfig, Field: "config_file"}
		}
		config = trustedConfigFile[0]
	}
	return &Launcher{executable: executable, configFile: config}, nil
}

// Executable returns the fixed path selected at construction time.
func (l *Launcher) Executable() string {
	if l == nil {
		return ""
	}
	return l.executable
}

// BuildArgs validates spec and returns the exact argv passed to OpenSSH. The
// returned slice contains no shell syntax and no password-bearing value.
func (l *Launcher) BuildArgs(spec LaunchSpec) ([]string, error) {
	if l == nil || !validAbsolutePath(l.executable) {
		return nil, &Error{Kind: ErrorInvalidExecutable, Field: "executable"}
	}
	target, err := normalizeTarget(spec.Target)
	if err != nil {
		return nil, err
	}
	if !validAbsolutePath(spec.KnownHostsFile) {
		return nil, &Error{Kind: ErrorInvalidKnownHosts, Field: "known_hosts_file"}
	}
	if target.Alias != "" && !validAbsolutePath(l.configFile) {
		return nil, &Error{Kind: ErrorInvalidConfig, Field: "config_file"}
	}
	interval, count := ServerAliveIntervalSecs, ServerAliveCountMax
	if spec.ServerAliveConfigured {
		interval, count = spec.ServerAliveIntervalSeconds, spec.ServerAliveCountMax
		if interval < 0 || interval > 3600 || count < 0 || count > 10 {
			return nil, &Error{Kind: ErrorInvalidServerAlive, Field: "server_alive"}
		}
	}

	args := []string{"-F", l.configPath(target.Alias), "-o", "StrictHostKeyChecking=yes", "-o", "UserKnownHostsFile=" + spec.KnownHostsFile, "-o", "GlobalKnownHostsFile=none", "-o", "UpdateHostKeys=no", "-o", "ConnectTimeout=" + strconv.Itoa(ConnectTimeoutSeconds), "-o", "ServerAliveInterval=" + strconv.Itoa(interval), "-o", "ServerAliveCountMax=" + strconv.Itoa(count), "-tt"}

	switch spec.Auth.Mode {
	case AuthKey:
		if !validAbsolutePath(spec.Auth.IdentityFile) {
			return nil, &Error{Kind: ErrorInvalidIdentity, Field: "identity_file"}
		}
		args = append(args, "-i", spec.Auth.IdentityFile, "-o", "IdentitiesOnly=yes")
	case AuthAgent:
		if spec.Auth.IdentityFile != "" {
			return nil, &Error{Kind: ErrorInvalidAgent, Field: "identity_file"}
		}
		if !validAbsolutePath(spec.Auth.AgentSocket) {
			return nil, &Error{Kind: ErrorInvalidAgent, Field: "agent_socket"}
		}
		args = append(args, "-o", "IdentityAgent="+spec.Auth.AgentSocket)
	case AuthInteractive:
		if spec.Auth.IdentityFile != "" || spec.Auth.AgentSocket != "" {
			return nil, &Error{Kind: ErrorInvalidTarget, Field: "auth_options"}
		}
		args = append(args, "-o", "BatchMode=no")
	case AuthPassword:
		if !spec.Auth.PasswordAskpass {
			return nil, &Error{Kind: ErrorPasswordForbidden, Field: "auth.mode"}
		}
		args = append(args, "-o", "PreferredAuthentications=password", "-o", "PubkeyAuthentication=no", "-o", "KbdInteractiveAuthentication=no", "-o", "PasswordAuthentication=yes", "-o", "BatchMode=no", "-o", "LogLevel=VERBOSE")
	default:
		return nil, &Error{Kind: ErrorUnsupportedAuth, Field: "auth.mode"}
	}

	if target.Alias != "" {
		args = append(args, target.Alias)
	} else {
		args = append(args, "-p", strconv.Itoa(target.Port), "-l", target.Username, target.Hostname)
	}
	return args, nil
}

// CommandContext creates an exec.Cmd with the fixed executable and argv. An
// empty environment is deliberate: callers must use explicit, non-secret SSH
// options; inherited variables cannot carry a password into this process.
func (l *Launcher) CommandContext(ctx context.Context, spec LaunchSpec) (*exec.Cmd, error) {
	args, err := l.BuildArgs(spec)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, l.executable, args...)
	cmd.Env = []string{}
	return cmd, nil
}

func (l *Launcher) configPath(alias string) string {
	if alias != "" {
		return l.configFile
	}
	if runtime.GOOS == "windows" {
		return `NUL`
	}
	return "/dev/null"
}

func normalizeTarget(target Target) (Target, error) {
	if target.Hostname != "" && target.Host != "" && target.Hostname != target.Host {
		return Target{}, &Error{Kind: ErrorInvalidTarget, Field: "host"}
	}
	if target.Hostname == "" {
		target.Hostname = target.Host
	}
	if target.Alias != "" {
		if !validAlias(target.Alias) {
			return Target{}, &Error{Kind: ErrorInvalidAlias, Field: "alias"}
		}
		if target.Hostname != "" || target.Username != "" || target.Port != 0 {
			return Target{}, &Error{Kind: ErrorInvalidTarget, Field: "alias_target"}
		}
		if target.Hostname == "" && target.Username == "" && target.Port == 0 {
			// Alias mode needs a trusted config. The check is made by BuildArgs
			// after target normalization so it can classify the config field.
		}
		return target, nil
	}
	if target.Hostname == "" {
		return Target{}, &Error{Kind: ErrorInvalidHost, Field: "hostname"}
	}
	if !validHost(target.Hostname) {
		return Target{}, &Error{Kind: ErrorInvalidHost, Field: "hostname"}
	}
	if !validUsername(target.Username) {
		return Target{}, &Error{Kind: ErrorInvalidUsername, Field: "username"}
	}
	if target.Port == 0 {
		target.Port = DefaultPort
	}
	if target.Port < 1 || target.Port > 65535 {
		return Target{}, &Error{Kind: ErrorInvalidPort, Field: "port"}
	}
	return target, nil
}

func validAbsolutePath(value string) bool {
	return value != "" && filepath.IsAbs(value) && !hasControl(value)
}

func hasControl(value string) bool {
	for _, r := range value {
		if r == '\x00' || unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func validAlias(value string) bool {
	if value == "" || strings.HasPrefix(value, "-") || hasControl(value) || len(value) > 255 {
		return false
	}
	for i, r := range value {
		if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.') || (i == 0 && r == '.') {
			return false
		}
	}
	return true
}

func validUsername(value string) bool {
	if value == "" || strings.HasPrefix(value, "-") || hasControl(value) || len(value) > 128 {
		return false
	}
	for i, r := range value {
		if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.' || r == '$') || (i == 0 && (r == '.' || r == '$')) {
			return false
		}
	}
	return true
}

func validHost(value string) bool {
	if value == "" || strings.HasPrefix(value, "-") || hasControl(value) || strings.ContainsAny(value, "@/\\[]*? \t") || len(value) > 253 {
		return false
	}
	if strings.Contains(value, ":") {
		// A bracketless address is safe because host and port are separate argv
		// entries. Zone identifiers are intentionally excluded here.
		return strings.Count(value, "%") == 0 && strings.Contains(value, ":") && validIPv6(value)
	}
	labels := strings.Split(value, ".")
	for _, label := range labels {
		if label == "" || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
		for _, r := range label {
			if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-') {
				return false
			}
		}
	}
	return true
}

func validIPv6(value string) bool {
	// Avoid importing net only for validation; this small parser rejects the
	// shell-significant forms before OpenSSH receives the value.
	parts := strings.Split(value, ":")
	if len(parts) < 3 || len(parts) > 8 {
		return false
	}
	compressed := strings.Count(value, "::")
	if compressed > 1 {
		return false
	}
	if compressed == 0 && len(parts) != 8 {
		return false
	}
	for _, part := range parts {
		if part == "" {
			continue
		}
		if len(part) > 4 {
			return false
		}
		for _, r := range part {
			if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
				return false
			}
		}
	}
	return true
}
