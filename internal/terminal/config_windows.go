package terminal

import (
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

// DefaultShell returns the native Windows default interactive shell.
func DefaultShell() string { return "powershell.exe" }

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
	env, err := childEnv(config.Env)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(shell, args...)
	if name == "cmd" && config.Command != nil {
		// CMD /s /c needs its own outer quotes, not CreateProcess argument escaping.
		cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: windows.ComposeCommandLine([]string{shell, "/d", "/s", "/c"}) + ` "` + *config.Command + `"`}
	}
	cmd.Dir = config.Cwd
	cmd.Env = env
	return cmd, nil
}
