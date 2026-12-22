//go:build windows

package terminalwin

import (
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

// DefaultShell returns the native Windows default interactive shell.
func DefaultShell() string { return "powershell.exe" }

// DefaultShellHelp describes the Windows shell selection for CLI help text.
func DefaultShellHelp() string { return "powershell.exe" }

// CommandArgs returns the Windows shell arguments used by the shared command
// builder. CMD keeps its special outer quoting via SysProcAttr.
func CommandArgs(shell string, login bool, command *string) (args []string, attr *syscall.SysProcAttr, seedTERM bool, err error) {
	name := strings.TrimSuffix(strings.ToLower(filepath.Base(shell)), ".exe")
	switch name {
	case "powershell", "pwsh":
		args = append(args, "-NoLogo")
		if command != nil {
			args = append(args, "-Command", "& { "+*command+" }; $ok = $?; if ($null -ne $LASTEXITCODE) { exit $LASTEXITCODE }; if (-not $ok) { exit 1 }")
		}
	case "cmd":
		if command != nil {
			args = []string{"/d", "/s", "/c", *command}
		}
	default:
		if login {
			args = append(args, "-l")
		}
		if command != nil {
			args = append(args, "-c", *command)
		}
	}
	if name == "cmd" && command != nil {
		// CMD /s /c needs its own outer quotes, not CreateProcess argument escaping.
		attr = &syscall.SysProcAttr{CmdLine: windows.ComposeCommandLine([]string{shell, "/d", "/s", "/c"}) + ` "` + *command + `"`}
	}
	return args, attr, false, nil
}
