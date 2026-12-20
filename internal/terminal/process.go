package terminal

import (
	"errors"
	"os/exec"
)

// ProcessSpec starts one executable directly. Args are passed to the process
// without shell parsing. It is intended for trusted internal launchers.
type ProcessSpec struct {
	Executable  string
	Args        []string
	Cwd         string
	Env         map[string]string
	Cols, Rows  int
	Scrollback  int
	Theme       string
	Interactive bool
}

// StartProcessSpec starts a PTY-backed process from a fixed executable and
// argv. In particular, it does not use Config.Command or a platform shell.
func StartProcessSpec(spec ProcessSpec) (*Terminal, error) {
	if spec.Executable == "" {
		return nil, errors.New("process executable is required")
	}
	env, err := childEnv(spec.Env)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(spec.Executable, append([]string(nil), spec.Args...)...)
	cmd.Dir = spec.Cwd
	cmd.Env = env
	return startCommand(cmd, spec.Cols, spec.Rows, spec.Scrollback, spec.Theme, !spec.Interactive)
}
