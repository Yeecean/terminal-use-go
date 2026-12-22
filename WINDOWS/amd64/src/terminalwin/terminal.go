//go:build windows

package terminalwin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"github.com/charmbracelet/x/xpty"
	"golang.org/x/sys/windows"
)

type Platform struct {
	pty        *xpty.ConPty
	output     *os.File
	ptyMu      sync.Mutex
	ptyOnce    sync.Once
	ptyClosed  bool
	ptyErr     error
	outputOnce sync.Once
	outputErr  error
}

// New starts cmd in a Windows ConPTY and returns the platform implementation.
func New(cmd *exec.Cmd, cols, rows int) (*Platform, error) {
	pty, err := StartProcess(cmd, cols, rows)
	if err != nil {
		return nil, err
	}
	var readHandle windows.Handle
	err = windows.DuplicateHandle(windows.CurrentProcess(), windows.Handle(pty.OutPipeReadFd()), windows.CurrentProcess(), &readHandle, 0, false, windows.DUPLICATE_SAME_ACCESS)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = xpty.WaitProcess(context.Background(), cmd)
		return nil, errors.Join(fmt.Errorf("duplicate output pipe: %w", err), closeWithDrain(pty))
	}
	return &Platform{pty: pty, output: os.NewFile(uintptr(readHandle), "conpty-output")}, nil
}

func (p *Platform) ReadOutput(buf []byte) (int, error) { return p.output.Read(buf) }

func (p *Platform) WritePTY(data []byte) (int, error) { return p.pty.Write(data) }

func (p *Platform) Resize(cols, rows int) error {
	p.ptyMu.Lock()
	defer p.ptyMu.Unlock()
	if p.ptyClosed {
		return os.ErrClosed
	}
	return p.pty.Resize(cols, rows)
}

func (p *Platform) WaitProcess(cmd *exec.Cmd, recordError func(error)) error {
	return xpty.WaitProcess(context.Background(), cmd)
}

func (p *Platform) NormalReadError(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, windows.ERROR_BROKEN_PIPE)
}

func (*Platform) OutputDrainTimeout() time.Duration { return 0 }

// PTY returns the underlying ConPTY for Windows handle tests.
func (p *Platform) PTY() *xpty.ConPty { return p.pty }

// OutputFile returns the duplicated ConPTY output pipe for handle tests.
func (p *Platform) OutputFile() *os.File { return p.output }

func (p *Platform) AfterProcessExit() error { return p.ClosePTY() }

func (p *Platform) ClosePTY() error {
	p.ptyOnce.Do(func() {
		p.ptyMu.Lock()
		defer p.ptyMu.Unlock()
		p.ptyClosed = true
		p.ptyErr = p.pty.Close()
	})
	p.ptyMu.Lock()
	defer p.ptyMu.Unlock()
	return p.ptyErr
}

func (p *Platform) CloseOutput() error {
	p.outputOnce.Do(func() { p.outputErr = p.output.Close() })
	return p.outputErr
}

func (p *Platform) StopProcess(cmd *exec.Cmd, processDone <-chan struct{}, recordError func(error)) error {
	var killErr error
	if err := cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		if errors.Is(err, syscall.EINVAL) {
			<-processDone
			if cmd.ProcessState != nil {
				err = nil
			}
		}
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			select {
			case <-processDone:
				if cmd.ProcessState != nil {
					err = nil
				}
			case <-time.After(time.Second):
			}
		}
		killErr = err
	}
	recordStopErrorBeforeClose(killErr, recordError, p.ClosePTY)
	return nil
}

// PTYError returns the error collected when the ConPTY was closed.
func (p *Platform) PTYError() error {
	p.ptyMu.Lock()
	defer p.ptyMu.Unlock()
	return p.ptyErr
}

func recordStopErrorBeforeClose(err error, recordError func(error), closePTY func() error) {
	if err != nil {
		recordError(fmt.Errorf("terminate process: %w", err))
	}
	_ = closePTY()
}
