//go:build linux

package terminal

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"github.com/charmbracelet/x/xpty"
	creackpty "github.com/creack/pty"
	"golang.org/x/sys/unix"
)

const linuxDrainTimeout = 100 * time.Millisecond

type terminalPlatform struct {
	master     *os.File
	masterFD   int
	wakeFD     int
	ptyMu      sync.Mutex
	ptyClosed  bool
	ptyOnce    sync.Once
	ptyErr     error
	outputOnce sync.Once
	outputErr  error
}

func startPlatform(cmd *exec.Cmd, cols, rows int) (*terminalPlatform, error) {
	master, err := creackpty.StartWithSize(cmd, &creackpty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
	if err != nil {
		return nil, err
	}
	cleanup := func(startErr error) (*terminalPlatform, error) {
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			_ = xpty.WaitProcess(context.Background(), cmd)
		}
		return nil, errors.Join(startErr, master.Close())
	}
	masterFD, err := rawFD(master)
	if err != nil {
		return cleanup(err)
	}
	if err = setNonblocking(masterFD); err != nil {
		return cleanup(err)
	}
	wakeFD, err := unix.Eventfd(0, unix.EFD_NONBLOCK|unix.EFD_CLOEXEC)
	if err != nil {
		return cleanup(err)
	}
	return &terminalPlatform{master: master, masterFD: masterFD, wakeFD: wakeFD}, nil
}

func rawFD(file *os.File) (int, error) {
	conn, err := file.SyscallConn()
	if err != nil {
		return -1, err
	}
	var fd int
	if err = conn.Control(func(raw uintptr) { fd = int(raw) }); err != nil {
		return -1, err
	}
	if fd < 0 {
		return -1, errors.New("invalid PTY descriptor")
	}
	return fd, nil
}

func setNonblocking(fd int) error {
	return unix.SetNonblock(fd, true)
}

func (t *Terminal) readOutput(buf []byte) (int, error) {
	for {
		n, err := unix.Read(t.masterFD, buf)
		if n > 0 {
			return n, nil
		}
		if err == nil {
			return 0, io.EOF
		}
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.EWOULDBLOCK) {
			if !t.waitIO(unix.POLLIN) {
				return 0, os.ErrClosed
			}
			continue
		}
		return 0, err
	}
}

func (t *Terminal) writePTY(data []byte) (int, error) {
	written := 0
	for written < len(data) {
		n, err := unix.Write(t.masterFD, data[written:])
		if n > 0 {
			written += n
			if written == len(data) {
				return written, nil
			}
		}
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.EWOULDBLOCK) {
			if !t.waitIO(unix.POLLOUT) {
				return written, ErrClosed
			}
			continue
		}
		if err == nil {
			if n == 0 {
				return written, io.ErrShortWrite
			}
			continue
		}
		return written, err
	}
	return written, nil
}

func (t *Terminal) waitIO(events int16) bool {
	fds := []unix.PollFd{
		{Fd: int32(t.masterFD), Events: events},
		{Fd: int32(t.wakeFD), Events: unix.POLLIN},
	}
	for {
		fds[0].Revents = 0
		fds[1].Revents = 0
		_, err := unix.Poll(fds, -1)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return false
		}
		if fds[1].Revents != 0 {
			return false
		}
		return fds[0].Revents != 0
	}
}

func (t *Terminal) resizePTY(cols, rows int) error {
	return unix.IoctlSetWinsize(t.masterFD, unix.TIOCSWINSZ, &unix.Winsize{Row: uint16(rows), Col: uint16(cols)})
}

func (t *Terminal) waitProcess() error {
	return xpty.WaitProcess(context.Background(), t.cmd)
}

func (*Terminal) normalReadError(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, syscall.EIO) || errors.Is(err, os.ErrClosed) || errors.Is(err, syscall.EBADF)
}

func (*Terminal) outputDrainTimeout() time.Duration { return linuxDrainTimeout }

// afterProcessExit never signals a group after the leader has been reaped:
// the numeric process-group ID could otherwise be reused. Closing the PTY
// master after the bounded drain hangs up the foreground terminal cleanly.
func (*Terminal) afterProcessExit() error { return nil }

func (t *Terminal) closePTY() error {
	t.ptyOnce.Do(func() {
		_ = t.closeOutput()
		t.ptyMu.Lock()
		t.ptyClosed = true
		masterErr := t.master.Close()
		wakeErr := unix.Close(t.wakeFD)
		t.ptyMu.Unlock()
		t.ptyErr = errors.Join(masterErr, wakeErr, t.outputErr)
	})
	return t.ptyErr
}

// closeOutput wakes pollers without closing the descriptor. The descriptor is
// closed only by closePTY after both I/O loops have stopped.
func (t *Terminal) closeOutput() error {
	t.outputOnce.Do(func() {
		var signal [8]byte
		binary.LittleEndian.PutUint64(signal[:], 1)
		if _, err := unix.Write(t.wakeFD, signal[:]); err != nil && !errors.Is(err, unix.EAGAIN) {
			t.outputErr = err
		}
	})
	return t.outputErr
}

func (t *Terminal) stopProcess() error {
	if t.cmd.Process == nil {
		return nil
	}
	select {
	case <-t.processDone:
		return nil
	default:
	}
	pgid := t.cmd.Process.Pid
	foreground := t.foregroundGroup()
	if foreground > 0 && foreground != pgid {
		if err := signalGroup(foreground, syscall.SIGTERM); err != nil {
			return err
		}
	}
	if err := signalGroup(pgid, syscall.SIGTERM); err != nil {
		return err
	}
	timer := time.NewTimer(300 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-t.processDone:
		return nil
	case <-timer.C:
	}
	select {
	case <-t.processDone:
		return nil
	default:
	}
	foreground = t.foregroundGroup()
	if foreground > 0 && foreground != pgid {
		if err := signalGroup(foreground, syscall.SIGKILL); err != nil {
			return err
		}
	}
	return signalGroup(pgid, syscall.SIGKILL)
}

func (t *Terminal) foregroundGroup() int {
	pgid, err := unix.IoctlGetInt(t.masterFD, unix.TIOCGPGRP)
	if err != nil {
		return 0
	}
	return pgid
}

func signalGroup(pgid int, signal syscall.Signal) error {
	if pgid <= 0 {
		return nil
	}
	err := syscall.Kill(-pgid, signal)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}
