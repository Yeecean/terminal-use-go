package terminal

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

type terminalPlatform struct {
	pty        *xpty.ConPty
	output     *os.File
	ptyMu      sync.Mutex
	ptyOnce    sync.Once
	ptyClosed  bool
	ptyErr     error
	outputOnce sync.Once
	outputErr  error
}

func startPlatform(cmd *exec.Cmd, cols, rows int) (*terminalPlatform, error) {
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
	return &terminalPlatform{pty: pty, output: os.NewFile(uintptr(readHandle), "conpty-output")}, nil
}

func (t *Terminal) readOutput(buf []byte) (int, error) { return t.output.Read(buf) }

func (t *Terminal) writePTY(data []byte) (int, error) { return t.pty.Write(data) }

func (t *Terminal) resizePTY(cols, rows int) error { return t.pty.Resize(cols, rows) }

func (t *Terminal) waitProcess() error {
	return xpty.WaitProcess(context.Background(), t.cmd)
}

func (t *Terminal) normalReadError(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, windows.ERROR_BROKEN_PIPE)
}

func (*Terminal) outputDrainTimeout() time.Duration { return 0 }

func (t *Terminal) afterProcessExit() error { return t.closePTY() }

func (t *Terminal) closePTY() error {
	t.ptyOnce.Do(func() {
		t.ptyMu.Lock()
		defer t.ptyMu.Unlock()
		t.ptyClosed = true
		t.ptyErr = t.pty.Close()
	})
	return t.ptyErr
}

func (t *Terminal) closeOutput() error {
	t.outputOnce.Do(func() { t.outputErr = t.output.Close() })
	return t.outputErr
}

func (t *Terminal) stopProcess() error {
	var killErr error
	if err := t.cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		if errors.Is(err, syscall.EINVAL) {
			<-t.processDone
			if t.cmd.ProcessState != nil {
				err = nil
			}
		}
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			select {
			case <-t.processDone:
				if t.cmd.ProcessState != nil {
					err = nil
				}
			case <-time.After(time.Second):
			}
		}
		killErr = err
	}
	recordStopErrorBeforeClose(killErr, t.recordError, t.closePTY)
	return nil
}

func recordStopErrorBeforeClose(err error, recordError func(error), closePTY func() error) {
	if err != nil {
		recordError(fmt.Errorf("terminate process: %w", err))
	}
	_ = closePTY()
}
