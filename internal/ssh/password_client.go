package ssh

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	gossh "golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"terminal-use-go/internal/terminal"
)

var (
	ErrPasswordHostKeyRejected = errors.New("SSH host key was rejected")
	ErrPasswordAuthentication  = errors.New("SSH password authentication failed")
)

// PasswordClientOptions is the non-secret connection shape plus the short
// lived password supplied by the credential boundary. Password is consumed
// during Start and is not copied into a terminal or session descriptor.
type PasswordClientOptions struct {
	Hostname       string
	Port           int
	Username       string
	Password       string
	KnownHostsFile string
	Timeout        time.Duration
	Cols           int
	Rows           int
	Scrollback     int
	Theme          string
}

// StartPasswordClient connects with x/crypto/ssh and returns a regular VT
// terminal backed by the remote PTY. It requests a real remote PTY, merges
// stdout and stderr into the terminal output stream, and forwards terminal
// writes and resize requests to the SSH session.
func StartPasswordClient(ctx context.Context, options PasswordClientOptions) (*terminal.Terminal, error) {
	if ctx == nil {
		return nil, errors.New("context is required")
	}
	if options.Hostname == "" || options.Username == "" || options.Password == "" {
		return nil, errors.New("SSH hostname, username, and password are required")
	}
	if options.Port < 1 || options.Port > 65535 {
		return nil, errors.New("SSH port must be between 1 and 65535")
	}
	if options.KnownHostsFile == "" {
		return nil, errors.New("SSH known_hosts file is required")
	}
	if options.Timeout <= 0 {
		options.Timeout = 20 * time.Second
	}
	hostKeyCallback, err := knownhosts.New(options.KnownHostsFile)
	if err != nil {
		return nil, fmt.Errorf("load SSH known_hosts: %w", err)
	}
	address := net.JoinHostPort(options.Hostname, fmt.Sprint(options.Port))
	password := options.Password
	config := &gossh.ClientConfig{
		User: options.Username,
		Auth: []gossh.AuthMethod{gossh.PasswordCallback(func() (string, error) {
			return password, nil
		})},
		HostKeyCallback: hostKeyCallback,
		Timeout:         options.Timeout,
	}

	conn, err := dialSSH(ctx, address, options.Timeout, config)
	if err != nil {
		return nil, err
	}
	// Drop the callback reference as soon as authentication has completed.
	password = ""
	config.Auth = nil

	client := gossh.NewClient(conn.conn, conn.chans, conn.requests)
	session, err := client.NewSession()
	if err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("create SSH session: %w", err)
	}
	stdin, err := session.StdinPipe()
	if err != nil {
		_ = session.Close()
		_ = client.Close()
		return nil, fmt.Errorf("create SSH stdin: %w", err)
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		_ = session.Close()
		_ = client.Close()
		return nil, fmt.Errorf("create SSH stdout: %w", err)
	}
	stderr, err := session.StderrPipe()
	if err != nil {
		_ = session.Close()
		_ = client.Close()
		return nil, fmt.Errorf("create SSH stderr: %w", err)
	}
	cols, rows := options.Cols, options.Rows
	if cols == 0 {
		cols = 120
	}
	if rows == 0 {
		rows = 30
	}
	if err := session.RequestPty("xterm-256color", rows, cols, gossh.TerminalModes{
		gossh.ECHO:          1,
		gossh.TTY_OP_ISPEED: 14400,
		gossh.TTY_OP_OSPEED: 14400,
	}); err != nil {
		_ = session.Close()
		_ = client.Close()
		return nil, fmt.Errorf("request SSH PTY: %w", err)
	}
	if err := session.Shell(); err != nil {
		_ = session.Close()
		_ = client.Close()
		return nil, fmt.Errorf("start SSH shell: %w", err)
	}
	if err := ctx.Err(); err != nil {
		_ = session.Close()
		_ = client.Close()
		return nil, err
	}

	outputReader, outputWriter := io.Pipe()
	var pumps sync.WaitGroup
	for _, source := range []io.Reader{stdout, stderr} {
		pumps.Add(1)
		go func(source io.Reader) {
			defer pumps.Done()
			_, _ = io.Copy(outputWriter, source)
		}(source)
	}
	go func() {
		pumps.Wait()
		_ = outputWriter.Close()
	}()

	var closeOnce sync.Once
	var closeErr error
	var transportMu sync.Mutex
	transportClosed := false
	closeTransport := func() error {
		closeOnce.Do(func() {
			transportMu.Lock()
			transportClosed = true
			transportMu.Unlock()
			_ = stdin.Close()
			_ = session.Close()
			_ = client.Close()
			// Once StartStream owns the pipe, the output pumps close the writer
			// after the SSH streams finish. Closing the reader here races with
			// readLoop and turns an expected disconnect into an I/O failure.
		})
		return closeErr
	}
	wait := func() (int, error) {
		err := session.Wait()
		if err == nil {
			return 0, nil
		}
		transportMu.Lock()
		wasClosed := transportClosed
		transportMu.Unlock()
		if wasClosed {
			return 0, nil
		}
		var exitErr *gossh.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.ExitStatus(), nil
		}
		return -1, err
	}
	resize := func(newCols, newRows int) error {
		return session.WindowChange(newRows, newCols)
	}
	term, err := terminal.StartStream(terminal.StreamSpec{
		Reader: outputReader, Writer: stdin, Close: closeTransport, Wait: wait, Resize: resize,
		Cols: cols, Rows: rows, Scrollback: options.Scrollback, Theme: options.Theme,
	})
	if err != nil {
		_ = closeTransport()
		_ = outputReader.Close()
		_ = outputWriter.Close()
		return nil, err
	}
	return term, nil
}

type sshHandshake struct {
	conn     gossh.Conn
	chans    <-chan gossh.NewChannel
	requests <-chan *gossh.Request
}

func dialSSH(ctx context.Context, address string, timeout time.Duration, config *gossh.ClientConfig) (sshHandshake, error) {
	dialer := net.Dialer{Timeout: timeout}
	raw, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		if ctx.Err() != nil {
			return sshHandshake{}, ctx.Err()
		}
		return sshHandshake{}, fmt.Errorf("SSH connection failed: %w", err)
	}
	deadline := time.Now().Add(timeout)
	_ = raw.SetDeadline(deadline)
	type result struct {
		conn     gossh.Conn
		chans    <-chan gossh.NewChannel
		requests <-chan *gossh.Request
		err      error
	}
	resultCh := make(chan result, 1)
	go func() {
		conn, chans, requests, err := gossh.NewClientConn(raw, address, config)
		resultCh <- result{conn: conn, chans: chans, requests: requests, err: err}
	}()
	select {
	case <-ctx.Done():
		_ = raw.Close()
		<-resultCh
		return sshHandshake{}, ctx.Err()
	case result := <-resultCh:
		if result.err != nil {
			_ = raw.Close()
			var keyErr *knownhosts.KeyError
			if errors.As(result.err, &keyErr) || strings.Contains(result.err.Error(), "knownhosts") {
				return sshHandshake{}, fmt.Errorf("%w: %v", ErrPasswordHostKeyRejected, result.err)
			}
			if strings.Contains(strings.ToLower(result.err.Error()), "unable to authenticate") {
				return sshHandshake{}, fmt.Errorf("%w: %v", ErrPasswordAuthentication, result.err)
			}
			return sshHandshake{}, fmt.Errorf("SSH handshake failed: %w", result.err)
		}
		_ = raw.SetDeadline(time.Time{})
		return sshHandshake{conn: result.conn, chans: result.chans, requests: result.requests}, nil
	}
}
