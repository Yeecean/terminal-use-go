//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"

	"github.com/charmbracelet/x/xpty"
	"golang.org/x/sys/windows"
)

// Spawn returns a process handle that xpty.Start otherwise leaves open.
func startOnPty(pty xpty.Pty, cmd *exec.Cmd) error {
	c, ok := pty.(*xpty.ConPty)
	if !ok {
		return fmt.Errorf("expected ConPTY, got %T", pty)
	}
	pid, raw, err := c.Spawn(cmd.Path, cmd.Args, &syscall.ProcAttr{Dir: cmd.Dir, Env: cmd.Env, Sys: cmd.SysProcAttr})
	if err != nil {
		return err
	}
	h := windows.Handle(raw)
	process, err := os.FindProcess(pid)
	if err != nil {
		killErr := windows.TerminateProcess(h, 1)
		_, waitErr := windows.WaitForSingleObject(h, 10000)
		return errors.Join(err, killErr, waitErr, windows.CloseHandle(h))
	}
	cmd.Process = process
	if err := windows.CloseHandle(h); err != nil {
		_ = process.Kill()
		_, _ = process.Wait()
		return fmt.Errorf("close spawn handle: %w", err)
	}
	return nil
}
