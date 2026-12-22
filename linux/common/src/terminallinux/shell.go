//go:build linux

package terminallinux

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

// DefaultShell prefers the user's configured shell and falls back to common
// POSIX shells when it is unset or unavailable.
func DefaultShell() string {
	if candidate := os.Getenv("SHELL"); candidate != "" && executable(candidate) {
		return candidate
	}
	for _, candidate := range []string{"/bin/bash", "/bin/sh"} {
		if executable(candidate) {
			return candidate
		}
	}
	return "/bin/sh"
}

func executable(path string) bool {
	resolved := path
	if !filepath.IsAbs(path) {
		var err error
		resolved, err = exec.LookPath(path)
		if err != nil {
			return false
		}
	}
	info, err := os.Stat(resolved)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

// DefaultShellHelp describes the Linux shell selection for CLI help text.
func DefaultShellHelp() string {
	return "$SHELL, /bin/bash, or /bin/sh"
}

// CommandArgs returns the POSIX shell arguments used by the shared command
// builder. Linux seeds TERM unless the caller supplied one.
func CommandArgs(shell string, login bool, command *string) (args []string, attr *syscall.SysProcAttr, seedTERM bool, err error) {
	if login {
		args = append(args, "-l")
	}
	if command != nil {
		args = append(args, "-c", *command)
	}
	return args, nil, true, nil
}
