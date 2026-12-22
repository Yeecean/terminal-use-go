package attach

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/signal"
	"syscall"

	xterm "github.com/charmbracelet/x/term"
	"golang.org/x/sys/unix"
)

func dialAttach(ctx context.Context, path string) (net.Conn, error) {
	resolvedPath, err := validateLocalSocket(path)
	if err != nil {
		return nil, err
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", resolvedPath)
	if err != nil {
		return nil, err
	}
	unixConn, ok := conn.(*net.UnixConn)
	if !ok {
		_ = conn.Close()
		return nil, errors.New("attach connection is not a Unix socket")
	}
	if err = checkPeerUID(unixConn); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

func enterClientConsole(inputTTY, outputTTY bool) (func() error, error) {
	if !inputTTY {
		return func() error { return nil }, nil
	}
	inputFD := os.Stdin.Fd()
	state, err := xterm.MakeRaw(inputFD)
	if err != nil {
		return nil, err
	}
	return func() error { return errors.Join(xterm.Restore(inputFD, state)) }, nil
}

func resizeEvents() (<-chan os.Signal, func()) {
	events := make(chan os.Signal, 1)
	signal.Notify(events, syscall.SIGWINCH)
	return events, func() { signal.Stop(events) }
}

func readClientInput(ctx context.Context, file *os.File, buf []byte) (int, error) {
	fd := int(file.Fd())
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		pollFDs := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		n, err := unix.Poll(pollFDs, 100)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return 0, err
		}
		if n == 0 {
			continue
		}
		read, err := unix.Read(fd, buf)
		if err == unix.EINTR || err == unix.EAGAIN || err == unix.EWOULDBLOCK {
			continue
		}
		if err != nil {
			return 0, err
		}
		if read == 0 {
			return 0, io.EOF
		}
		return read, nil
	}
}

func waitClientInput(done <-chan struct{}) {
	<-done
}

func isExpectedDisconnect(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE)
}
