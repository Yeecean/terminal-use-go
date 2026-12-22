package terminal

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"time"

	"terminal-use-go/internal/platform"
	"tuios.dev/shot"
)

// DefaultShell returns the platform default interactive shell.
func DefaultShell() string { return platform.TerminalDefaultShell() }

// commandFor builds a shell command from the portable Config fields and the
// platform's shell argument policy.
func commandFor(config Config) (*exec.Cmd, error) {
	shell := config.Shell
	if shell == "" {
		shell = platform.TerminalDefaultShell()
	}
	args, attr, seedTERM, err := platform.TerminalCommandArgs(shell, config.Login, config.Command)
	if err != nil {
		return nil, err
	}
	overrides := config.Env
	if seedTERM {
		if _, ok := overrides["TERM"]; !ok {
			cloned := make(map[string]string, len(overrides)+1)
			for key, value := range overrides {
				cloned[key] = value
			}
			cloned["TERM"] = "xterm-256color"
			overrides = cloned
		}
	}
	env, err := childEnv(overrides)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(shell, args...)
	cmd.SysProcAttr = attr
	cmd.Dir = config.Cwd
	cmd.Env = env
	return cmd, nil
}

func fallbackFonts() []shot.Font { return platform.TerminalFonts() }

func (t *Terminal) readOutput(buf []byte) (int, error) {
	if t.plat == nil {
		return 0, ErrClosed
	}
	return t.plat.ReadOutput(buf)
}

func (t *Terminal) writePTY(data []byte) (int, error) {
	if t.plat == nil {
		return 0, ErrClosed
	}
	n, err := t.plat.WritePTY(data)
	if errors.Is(err, os.ErrClosed) {
		return n, ErrClosed
	}
	return n, err
}

func (t *Terminal) resizePTY(cols, rows int) error {
	if t.plat == nil {
		return ErrClosed
	}
	err := t.plat.Resize(cols, rows)
	if errors.Is(err, os.ErrClosed) {
		return ErrClosed
	}
	return err
}

func (t *Terminal) waitProcess() error {
	if t.plat == nil {
		return ErrClosed
	}
	return t.plat.WaitProcess(t.cmd, t.recordError)
}

func (t *Terminal) normalReadError(err error) bool {
	if t.plat == nil {
		return errors.Is(err, io.EOF) || errors.Is(err, os.ErrClosed) || errors.Is(err, ErrClosed)
	}
	return t.plat.NormalReadError(err)
}

func (t *Terminal) outputDrainTimeout() time.Duration {
	if t.plat == nil {
		return 0
	}
	return t.plat.OutputDrainTimeout()
}

func (t *Terminal) afterProcessExit() error {
	if t.plat == nil {
		return nil
	}
	return t.plat.AfterProcessExit()
}

func (t *Terminal) closeOutput() error {
	if t.plat == nil {
		return nil
	}
	return t.plat.CloseOutput()
}

func (t *Terminal) closePTY() error {
	if t.plat == nil {
		return nil
	}
	return t.plat.ClosePTY()
}

func (t *Terminal) stopProcess() error {
	if t.plat == nil {
		return nil
	}
	return t.plat.StopProcess(t.cmd, t.processDone, t.recordError)
}

func (t *Terminal) ptyError() error {
	if t.plat == nil {
		return nil
	}
	return t.plat.PTYError()
}
