//go:build linux

package terminallinux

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
	OpenPidfd = unix.PidfdOpen
	ReadProc  = os.ReadDir
)

type Platform struct {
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

// New starts cmd on a Linux PTY and returns the platform implementation used
// by the shared terminal engine.
func New(cmd *exec.Cmd, cols, rows int) (*Platform, error) {
	master, err := creackpty.StartWithSize(cmd, &creackpty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
	if err != nil {
		return nil, err
	}
	cleanup := func(startErr error) (*Platform, error) {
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
	return &Platform{master: master, masterFD: masterFD, wakeFD: wakeFD}, nil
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

func (p *Platform) ReadOutput(buf []byte) (int, error) {
	for {
		n, err := unix.Read(p.masterFD, buf)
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
			if !p.waitIO(unix.POLLIN) {
				return 0, os.ErrClosed
			}
			continue
		}
		return 0, err
	}
}

func (p *Platform) WritePTY(data []byte) (int, error) {
	written := 0
	for written < len(data) {
		n, err := unix.Write(p.masterFD, data[written:])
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
			if !p.waitIO(unix.POLLOUT) {
				return written, os.ErrClosed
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

func (p *Platform) waitIO(events int16) bool {
	fds := []unix.PollFd{
		{Fd: int32(p.masterFD), Events: events},
		{Fd: int32(p.wakeFD), Events: unix.POLLIN},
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

func (p *Platform) Resize(cols, rows int) error {
	p.ptyMu.Lock()
	defer p.ptyMu.Unlock()
	if p.ptyClosed {
		return os.ErrClosed
	}
	return unix.IoctlSetWinsize(p.masterFD, unix.TIOCSWINSZ, &unix.Winsize{Row: uint16(rows), Col: uint16(cols)})
}

func (p *Platform) WaitProcess(cmd *exec.Cmd, recordError func(error)) error {
	pid := cmd.Process.Pid
	exitErr := waitLinuxExitWithoutReap(pid)
	if exitErr == nil {
		var cleanupErr error
		p.lifecycleMu.Lock()
		if !p.processExitHandled {
			cleanupErr = terminateLinuxSession(pid, linuxTermGrace)
			p.processExitHandled = true
		}
		p.lifecycleMu.Unlock()
		if cleanupErr != nil {
			recordError(errors.Join(errors.New("cleanup terminal session"), cleanupErr))
		}
		return xpty.WaitProcess(context.Background(), cmd)
	}
	if errors.Is(exitErr, unix.ECHILD) {
		p.lifecycleMu.Lock()
		p.processExitHandled = true
		p.lifecycleMu.Unlock()
		return xpty.WaitProcess(context.Background(), cmd)
	}

	p.lifecycleMu.Lock()
	p.reapWithoutBarrier = true
	p.lifecycleMu.Unlock()
	waitErr := xpty.WaitProcess(context.Background(), cmd)
	p.lifecycleMu.Lock()
	p.reapWithoutBarrier = false
	p.processExitHandled = true
	p.lifecycleMu.Unlock()
	recordError(errors.Join(errors.New("wait for terminal process without barrier"), exitErr))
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

func (*Platform) NormalReadError(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, syscall.EIO) || errors.Is(err, os.ErrClosed) || errors.Is(err, syscall.EBADF)
}

func (*Platform) OutputDrainTimeout() time.Duration { return linuxDrainTimeout }

// afterProcessExit is a no-op because waitProcess cleans the terminal session
// while the exited leader is still an unreaped zombie, before its PID can be
// reused.
func (*Platform) AfterProcessExit() error { return nil }

func (p *Platform) ClosePTY() error {
	p.ptyOnce.Do(func() {
		_ = p.CloseOutput()
		p.ptyMu.Lock()
		p.ptyClosed = true
		masterErr := p.master.Close()
		wakeErr := unix.Close(p.wakeFD)
		p.ptyErr = errors.Join(masterErr, wakeErr, p.outputErr)
		p.ptyMu.Unlock()
	})
	p.ptyMu.Lock()
	defer p.ptyMu.Unlock()
	return p.ptyErr
}

// closeOutput wakes pollers without closing the descriptor. The descriptor is
// closed only by closePTY after both I/O loops have stopped.
func (p *Platform) CloseOutput() error {
	p.outputOnce.Do(func() {
		var signal [8]byte
		binary.LittleEndian.PutUint64(signal[:], 1)
		if _, err := unix.Write(p.wakeFD, signal[:]); err != nil && !errors.Is(err, unix.EAGAIN) {
			p.outputErr = err
		}
	})
	return p.outputErr
}

func (p *Platform) StopProcess(cmd *exec.Cmd, processDone <-chan struct{}, recordError func(error)) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	p.lifecycleMu.Lock()
	if p.processExitHandled {
		p.lifecycleMu.Unlock()
		return nil
	}
	if p.reapWithoutBarrier {
		p.lifecycleMu.Unlock()
		return p.stopProcessWithoutBarrier(cmd, processDone, recordError)
	}
	err := terminateLinuxSession(cmd.Process.Pid, linuxTermGrace)
	if err == nil {
		p.processExitHandled = true
	}
	p.lifecycleMu.Unlock()
	return err
}

func (p *Platform) stopProcessWithoutBarrier(cmd *exec.Cmd, processDone <-chan struct{}, recordError func(error)) error {
	termErr := cmd.Process.Signal(syscall.SIGTERM)
	if errors.Is(termErr, os.ErrProcessDone) {
		return nil
	}
	timer := time.NewTimer(linuxTermGrace)
	defer timer.Stop()
	select {
	case <-processDone:
		if errors.Is(termErr, os.ErrProcessDone) {
			return nil
		}
		return termErr
	case <-timer.C:
	}
	killErr := cmd.Process.Kill()
	if errors.Is(termErr, os.ErrProcessDone) {
		termErr = nil
	}
	if errors.Is(killErr, os.ErrProcessDone) {
		killErr = nil
	}
	return errors.Join(termErr, killErr)
}

// PTYError returns the error collected when the PTY was closed.
func (p *Platform) PTYError() error {
	p.ptyMu.Lock()
	defer p.ptyMu.Unlock()
	return p.ptyErr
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
	entries, err := ReadProc("/proc")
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
	fd, err := OpenPidfd(pid, 0)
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

// MasterFile returns the PTY master for tests that inspect descriptor state.
func (p *Platform) MasterFile() *os.File { return p.master }

// MasterFD returns the PTY master descriptor for tests.
func (p *Platform) MasterFD() int { return p.masterFD }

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
