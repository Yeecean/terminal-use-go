//go:build linux

package terminal

import (
	"os"
	"os/exec"
	"path/filepath"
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

func commandFor(config Config) (*exec.Cmd, error) {
	shell := config.Shell
	if shell == "" {
		shell = DefaultShell()
	}
	var args []string
	if config.Login {
		args = append(args, "-l")
	}
	if config.Command != nil {
		args = append(args, "-c", *config.Command)
	}
	overrides := config.Env
	if _, ok := overrides["TERM"]; !ok {
		cloned := make(map[string]string, len(overrides)+1)
		for key, value := range overrides {
			cloned[key] = value
		}
		cloned["TERM"] = "xterm-256color"
		overrides = cloned
	}
	env, err := childEnv(overrides)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(shell, args...)
	cmd.Dir = config.Cwd
	cmd.Env = env
	return cmd, nil
}
