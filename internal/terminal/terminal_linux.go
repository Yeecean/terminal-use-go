//go:build linux

package terminal

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/charmbracelet/x/xpty"
	creackpty "github.com/creack/pty"
	"golang.org/x/sys/unix"
)

const (
	linuxDrainTimeout = 100 * time.Millisecond
	linuxTermGrace    = 300 * time.Millisecond
)

var (
	openLinuxPidfd = unix.PidfdOpen
	readLinuxProc  = os.ReadDir
)

type terminalPlatform struct {
	master             *os.File
	masterFD           int
	wakeFD             int
	ptyMu              sync.Mutex
	ptyClosed          bool
	ptyOnce            sync.Once
	ptyErr             error
	outputOnce         sync.Once
	outputErr          error
	lifecycleMu        sync.Mutex
	processExitHandled bool
	reapWithoutBarrier bool
}

func startPlatform(cmd *exec.Cmd, cols, rows int) (*terminalPlatform, error) {
	master, err := creackpty.StartWithSize(cmd, &creackpty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
	if err != nil {
		return nil, err
	}
	cleanup := func(startErr error) (*terminalPlatform, error) {
		var cleanupErr error
		if cmd.Process != nil {
			cleanupErr = terminateLinuxSession(cmd.Process.Pid, 0)
			_ = xpty.WaitProcess(context.Background(), cmd)
		}
		return nil, errors.Join(startErr, cleanupErr, master.Close())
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
	pid := t.cmd.Process.Pid
	exitErr := waitLinuxExitWithoutReap(pid)
	if exitErr == nil {
		var cleanupErr error
		t.lifecycleMu.Lock()
		if !t.processExitHandled {
			cleanupErr = terminateLinuxSession(pid, linuxTermGrace)
			t.processExitHandled = true
		}
		t.lifecycleMu.Unlock()
		if cleanupErr != nil {
			t.recordError(errors.Join(errors.New("cleanup terminal session"), cleanupErr))
		}
		return xpty.WaitProcess(context.Background(), t.cmd)
	}
	if errors.Is(exitErr, unix.ECHILD) {
		t.lifecycleMu.Lock()
		t.processExitHandled = true
		t.lifecycleMu.Unlock()
		return xpty.WaitProcess(context.Background(), t.cmd)
	}

	t.lifecycleMu.Lock()
	t.reapWithoutBarrier = true
	t.lifecycleMu.Unlock()
	waitErr := xpty.WaitProcess(context.Background(), t.cmd)
	t.lifecycleMu.Lock()
	t.reapWithoutBarrier = false
	t.processExitHandled = true
	t.lifecycleMu.Unlock()
	t.recordError(errors.Join(errors.New("wait for terminal process without barrier"), exitErr))
	return waitErr
}

func waitLinuxExitWithoutReap(pid int) error {
	var info unix.Siginfo
	for {
		err := unix.Waitid(unix.P_PID, pid, &info, unix.WEXITED|unix.WNOWAIT, nil)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		return err
	}
}

func (*Terminal) normalReadError(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, syscall.EIO) || errors.Is(err, os.ErrClosed) || errors.Is(err, syscall.EBADF)
}

func (*Terminal) outputDrainTimeout() time.Duration { return linuxDrainTimeout }

// afterProcessExit is a no-op because waitProcess cleans the terminal session
// while the exited leader is still an unreaped zombie, before its PID can be
// reused.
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
	t.lifecycleMu.Lock()
	if t.processExitHandled {
		t.lifecycleMu.Unlock()
		return nil
	}
	if t.reapWithoutBarrier {
		t.lifecycleMu.Unlock()
		return t.stopProcessWithoutBarrier()
	}
	err := terminateLinuxSession(t.cmd.Process.Pid, linuxTermGrace)
	if err == nil {
		t.processExitHandled = true
	}
	t.lifecycleMu.Unlock()
	return err
}

func (t *Terminal) stopProcessWithoutBarrier() error {
	termErr := t.cmd.Process.Signal(syscall.SIGTERM)
	if errors.Is(termErr, os.ErrProcessDone) {
		return nil
	}
	timer := time.NewTimer(linuxTermGrace)
	defer timer.Stop()
	select {
	case <-t.processDone:
		if errors.Is(termErr, os.ErrProcessDone) {
			return nil
		}
		return termErr
	case <-timer.C:
	}
	killErr := t.cmd.Process.Kill()
	if errors.Is(termErr, os.ErrProcessDone) {
		termErr = nil
	}
	if errors.Is(killErr, os.ErrProcessDone) {
		killErr = nil
	}
	return errors.Join(termErr, killErr)
}

func terminateLinuxSession(sid int, grace time.Duration) error {
	var resultErr error
	deadline := time.Now().Add(grace)
	pinned := make(map[int]int)
	defer func() {
		for _, fd := range pinned {
			_ = unix.Close(fd)
		}
	}()

	resultErr = errors.Join(resultErr, signalGroup(sid, syscall.SIGTERM))
	members, scanErr := linuxSessionMembers(sid)
	incomplete := scanErr != nil
	if scanErr != nil {
		resultErr = errors.Join(resultErr, scanErr)
	}
	for _, pid := range members {
		fd, openErr := pinLinuxSessionProcess(sid, pid)
		if openErr != nil {
			incomplete = true
			if !errors.Is(openErr, unix.ENOSYS) && !errors.Is(openErr, unix.EINVAL) && !errors.Is(openErr, unix.EOPNOTSUPP) {
				resultErr = errors.Join(resultErr, openErr)
			}
			continue
		}
		if fd < 0 {
			continue
		}
		pinned[pid] = fd
		resultErr = errors.Join(resultErr, signalLinuxPinned(sid, pid, fd, syscall.SIGTERM))
	}
	if incomplete {
		if remaining := time.Until(deadline); remaining > 0 {
			time.Sleep(remaining)
		}
	} else {
		ready, pollErr := waitLinuxPinned(pinned, deadline)
		if pollErr != nil {
			resultErr = errors.Join(resultErr, pollErr)
		}
		if ready {
			return resultErr
		}
	}

	resultErr = errors.Join(resultErr, signalGroup(sid, syscall.SIGKILL))
	for pid, fd := range pinned {
		resultErr = errors.Join(resultErr, signalLinuxPinned(sid, pid, fd, syscall.SIGKILL))
	}
	return resultErr
}

func linuxSessionMembers(sid int) ([]int, error) {
	entries, err := readLinuxProc("/proc")
	if err != nil {
		return nil, err
	}
	members := make([]int, 0, 4)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 {
			continue
		}
		session, err := unix.Getsid(pid)
		if err != nil || session != sid {
			continue
		}
		members = append(members, pid)
	}
	return members, nil
}

func pinLinuxSessionProcess(sid, pid int) (int, error) {
	fd, err := openLinuxPidfd(pid, 0)
	if err != nil {
		if errors.Is(err, unix.ESRCH) {
			return -1, nil
		}
		return -1, err
	}
	session, err := unix.Getsid(pid)
	if err != nil {
		_ = unix.Close(fd)
		if errors.Is(err, unix.ESRCH) {
			return -1, nil
		}
		return -1, err
	}
	if session != sid {
		_ = unix.Close(fd)
		return -1, nil
	}
	return fd, nil
}

func signalLinuxPinned(sid, pid, fd int, signal syscall.Signal) error {
	session, err := unix.Getsid(pid)
	if err != nil {
		if errors.Is(err, unix.ESRCH) {
			return nil
		}
		return err
	}
	if session != sid {
		return nil
	}
	return sendLinuxPidfd(fd, signal)
}

func sendLinuxPidfd(fd int, signal syscall.Signal) error {
	for {
		err := unix.PidfdSendSignal(fd, unix.Signal(signal), nil, 0)
		if errors.Is(err, unix.ESRCH) {
			return nil
		}
		if errors.Is(err, unix.EINTR) {
			continue
		}
		return err
	}
}

func waitLinuxPinned(pinned map[int]int, deadline time.Time) (bool, error) {
	if len(pinned) == 0 {
		return false, nil
	}
	ready := make(map[int]bool, len(pinned))
	for {
		pfds := make([]unix.PollFd, 0, len(pinned))
		for _, fd := range pinned {
			if ready[fd] {
				continue
			}
			pfds = append(pfds, unix.PollFd{Fd: int32(fd), Events: unix.POLLIN})
		}
		if len(pfds) == 0 {
			return true, nil
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return false, nil
		}
		timeout := int((remaining + time.Millisecond - 1) / time.Millisecond)
		n, err := unix.Poll(pfds, timeout)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return false, err
		}
		if n == 0 {
			return false, nil
		}
		for i := range pfds {
			if pfds[i].Revents != 0 {
				ready[int(pfds[i].Fd)] = true
			}
		}
	}
}

func signalGroup(pgid int, signal syscall.Signal) error {
	if pgid <= 0 {
		return nil
	}
	for {
		err := syscall.Kill(-pgid, signal)
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		return err
	}
}
