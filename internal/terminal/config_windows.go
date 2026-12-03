package terminal

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

// AuthTokenEnv is the HTTP bearer token; it never reaches spawned shells.
const AuthTokenEnv = "TERMINAL_USE_HTTP_TOKEN"

// Config describes a Windows terminal process. A nil Command starts an
// interactive shell; a non-nil Command runs through that shell and exits.
type Config struct {
	Shell      string
	Command    *string
	Cwd        string
	Env        map[string]string
	Login      bool
	Cols       int
	Rows       int
	Scrollback int
	Theme      string
}

func commandFor(config Config) (*exec.Cmd, error) {
	shell := config.Shell
	if shell == "" {
		shell = "powershell.exe"
	}
	name := strings.TrimSuffix(strings.ToLower(filepath.Base(shell)), ".exe")
	var args []string
	switch name {
	case "powershell", "pwsh":
		args = append(args, "-NoLogo")
		if config.Command != nil {
			args = append(args, "-Command", "& { "+*config.Command+" }; $ok = $?; if ($null -ne $LASTEXITCODE) { exit $LASTEXITCODE }; if (-not $ok) { exit 1 }")
		}
	case "cmd":
		if config.Command != nil {
			args = []string{"/d", "/s", "/c", *config.Command}
		}
	default:
		if config.Login {
			args = append(args, "-l")
		}
		if config.Command != nil {
			args = append(args, "-c", *config.Command)
		}
	}
	keys := make([]string, 0, len(config.Env))
	for key, value := range config.Env {
		if key == "" || strings.ContainsAny(key, "=\x00") || strings.ContainsRune(value, '\x00') {
			return nil, fmt.Errorf("invalid environment variable %q", key)
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	cmd := exec.Command(shell, args...)
	if name == "cmd" && config.Command != nil {
		// CMD /s /c needs its own outer quotes, not CreateProcess argument escaping.
		cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: windows.ComposeCommandLine([]string{shell, "/d", "/s", "/c"}) + ` "` + *config.Command + `"`}
	}
	cmd.Dir = config.Cwd
	cmd.Env = childEnv()
	for _, key := range keys {
		cmd.Env = append(cmd.Env, key+"="+config.Env[key])
	}
	return cmd, nil
}

// childEnv inherits this process's environment without the HTTP token.
// Windows environment names are case-insensitive.
func childEnv() []string {
	env := os.Environ()
	filtered := make([]string, 0, len(env))
	for _, entry := range env {
		if key, _, _ := strings.Cut(entry, "="); strings.EqualFold(key, AuthTokenEnv) {
			continue
		}
		filtered = append(filtered, entry)
	}
	return filtered
}
