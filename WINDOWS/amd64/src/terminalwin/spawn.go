//go:build windows

package terminalwin

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"

	"github.com/charmbracelet/x/xpty"
	"golang.org/x/sys/windows"
)

// StartProcess starts cmd in a new ConPTY. The caller drains PTY output,
// waits once with xpty.WaitProcess, and closes the PTY.
func StartProcess(cmd *exec.Cmd, cols, rows int) (*xpty.ConPty, error) {
	if cmd == nil {
		return nil, errors.New("command is required")
	}
	if cmd.Err != nil {
		return nil, cmd.Err
	}
	if cmd.Path == "" {
		return nil, errors.New("command executable is required")
	}
	if cmd.Process != nil {
		return nil, errors.New("command already started")
	}
	if cols < 1 || cols > 1000 || rows < 1 || rows > 1000 {
		return nil, fmt.Errorf("terminal dimensions must be between 1 and 1000, got %dx%d", cols, rows)
	}
	pty, err := xpty.NewConPty(cols, rows)
	if err != nil {
		return nil, err
	}
	args := cmd.Args
	if len(args) == 0 {
		args = []string{cmd.Path}
	}
	pid, raw, err := pty.Spawn(cmd.Path, args, &syscall.ProcAttr{Dir: cmd.Dir, Env: cmd.Env, Sys: cmd.SysProcAttr})
	if err != nil {
		return nil, errors.Join(err, pty.Close())
	}
	handle := windows.Handle(raw)
	process, err := os.FindProcess(pid)
	if err != nil {
		killErr := windows.TerminateProcess(handle, 1)
		result, waitErr := windows.WaitForSingleObject(handle, 10000)
		if waitErr == nil && result != windows.WAIT_OBJECT_0 {
			waitErr = fmt.Errorf("process wait status 0x%x", result)
		}
		return nil, errors.Join(err, killErr, waitErr, windows.CloseHandle(handle), closeWithDrain(pty))
	}
	// os.FindProcess acquires its own handle; Spawn's handle belongs to us.
	if err := windows.CloseHandle(handle); err != nil {
		killErr := process.Kill()
		_, waitErr := process.Wait()
		return nil, errors.Join(fmt.Errorf("close spawn handle: %w", err), killErr, waitErr, closeWithDrain(pty))
	}
	cmd.Process = process
	return pty, nil
}

// A started console can still have pending output when setup fails.
func closeWithDrain(pty *xpty.ConPty) error {
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		_, _ = io.Copy(io.Discard, pty)
	}()
	err := pty.Close()
	<-drained
	return err
}
