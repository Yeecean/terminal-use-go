//go:build unix

package main

import (
	"os/exec"
	"syscall"

	"github.com/charmbracelet/x/xpty"
)

// startOnPty gives the child a controlling terminal. xpty's UnixPty.Start only
// wires stdio, which leaves bash without job control ("no job control in this
// shell") and breaks foreground-process-group queries.
func startOnPty(pty xpty.Pty, cmd *exec.Cmd) error {
	slave := pty.(*xpty.UnixPty).Slave()
	cmd.Stdin = slave
	cmd.Stdout = slave
	cmd.Stderr = slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	return cmd.Start()
}
