package ssh

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	gossh "golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

type passwordTestServer struct {
	listener net.Listener
	signer   gossh.Signer
	password string
	resizes  chan [2]int
	closed   chan struct{}
	wg       sync.WaitGroup
}

func newPasswordTestServer(t *testing.T, password string) *passwordTestServer {
	t.Helper()
	_, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := gossh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &passwordTestServer{listener: listener, signer: signer, password: password, resizes: make(chan [2]int, 4), closed: make(chan struct{})}
	s.wg.Add(1)
	go s.serve()
	t.Cleanup(func() {
		close(s.closed)
		_ = s.listener.Close()
		s.wg.Wait()
	})
	return s
}

func (s *passwordTestServer) address() string { return s.listener.Addr().String() }

func (s *passwordTestServer) knownHosts(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "known_hosts")
	line := knownhosts.Line([]string{"[" + s.listener.Addr().(*net.TCPAddr).IP.String() + "]:" + fmt.Sprint(s.listener.Addr().(*net.TCPAddr).Port)}, s.signer.PublicKey()) + "\n"
	if err := os.WriteFile(path, []byte(line), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func (s *passwordTestServer) serve() {
	defer s.wg.Done()
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.handle(conn)
		}()
	}
}

func (s *passwordTestServer) handle(raw net.Conn) {
	config := &gossh.ServerConfig{PasswordCallback: func(meta gossh.ConnMetadata, password []byte) (*gossh.Permissions, error) {
		if meta.User() == "tester" && string(password) == s.password {
			return nil, nil
		}
		return nil, errors.New("bad password")
	}}
	config.AddHostKey(s.signer)
	conn, channels, requests, err := gossh.NewServerConn(raw, config)
	if err != nil {
		return
	}
	defer conn.Close()
	go gossh.DiscardRequests(requests)
	for channel := range channels {
		if channel.ChannelType() != "session" {
			_ = channel.Reject(gossh.UnknownChannelType, "session required")
			continue
		}
		ch, reqs, err := channel.Accept()
		if err != nil {
			continue
		}
		go s.handleSession(ch, reqs)
	}
}

func (s *passwordTestServer) handleSession(ch gossh.Channel, requests <-chan *gossh.Request) {
	defer ch.Close()
	for req := range requests {
		switch req.Type {
		case "pty-req":
			var pty struct {
				Term                      string
				Cols, Rows, Width, Height uint32
			}
			_ = gossh.Unmarshal(req.Payload, &pty)
			_ = req.Reply(true, nil)
		case "window-change":
			var size struct{ Cols, Rows, Width, Height uint32 }
			_ = gossh.Unmarshal(req.Payload, &size)
			s.resizes <- [2]int{int(size.Cols), int(size.Rows)}
			_ = req.Reply(true, nil)
		case "shell":
			_ = req.Reply(true, nil)
			_, _ = ch.Write([]byte("ready\r\n"))
			go s.readShell(ch)
		default:
			_ = req.Reply(false, nil)
		}
	}
}

func (s *passwordTestServer) readShell(ch gossh.Channel) {
	reader := bufio.NewReader(ch)
	for {
		line, err := reader.ReadString('\n')
		if strings.Contains(line, "exit") {
			_, _ = ch.SendRequest("exit-status", false, gossh.Marshal(struct{ Status uint32 }{0}))
			_ = ch.Close()
			return
		}
		if err != nil {
			return
		}
	}
}

func TestStartPasswordClientAuthenticatesWithStrictHostKeyAndResizes(t *testing.T) {
	server := newPasswordTestServer(t, "correct")
	term, err := StartPasswordClient(context.Background(), PasswordClientOptions{
		Hostname: "127.0.0.1", Port: server.listener.Addr().(*net.TCPAddr).Port, Username: "tester", Password: "correct",
		KnownHostsFile: server.knownHosts(t), Cols: 80, Rows: 24, Scrollback: 100, Theme: "dark", Timeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	select {
	case <-term.Activity():
	case <-time.After(2 * time.Second):
		t.Fatal("SSH PTY output did not arrive")
	}
	if err := term.Resize(100, 40); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-server.resizes:
		if got != [2]int{100, 40} {
			t.Fatalf("resize = %v, want [100 40]", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("SSH resize did not arrive")
	}
	if err := term.Write(context.Background(), []byte("exit\n")); err != nil {
		t.Fatal(err)
	}
	result, err := term.Wait(context.Background())
	if err != nil || result.ExitCode != 0 || result.Err != nil {
		t.Fatalf("result = %+v, wait error = %v", result, err)
	}
}

func TestStartPasswordClientRejectsWrongPasswordAndHostKey(t *testing.T) {
	server := newPasswordTestServer(t, "correct")
	_, err := StartPasswordClient(context.Background(), PasswordClientOptions{
		Hostname: "127.0.0.1", Port: server.listener.Addr().(*net.TCPAddr).Port, Username: "tester", Password: "wrong",
		KnownHostsFile: server.knownHosts(t), Timeout: 2 * time.Second,
	})
	if !errors.Is(err, ErrPasswordAuthentication) {
		t.Fatalf("wrong password error = %v", err)
	}
	empty := filepath.Join(t.TempDir(), "empty_known_hosts")
	if err := os.WriteFile(empty, nil, 0600); err != nil {
		t.Fatal(err)
	}
	_, err = StartPasswordClient(context.Background(), PasswordClientOptions{
		Hostname: "127.0.0.1", Port: server.listener.Addr().(*net.TCPAddr).Port, Username: "tester", Password: "correct",
		KnownHostsFile: empty, Timeout: 2 * time.Second,
	})
	if !errors.Is(err, ErrPasswordHostKeyRejected) {
		t.Fatalf("unknown host key error = %v", err)
	}
}

func TestStartPasswordClientCancellationClosesHandshake(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr == nil {
			accepted <- conn
		}
	}()
	path := filepath.Join(t.TempDir(), "known_hosts")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err = StartPasswordClient(ctx, PasswordClientOptions{Hostname: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port, Username: "tester", Password: "correct", KnownHostsFile: path, Timeout: time.Second})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cancel error = %v", err)
	}
	select {
	case conn := <-accepted:
		_ = conn.SetReadDeadline(time.Now().Add(time.Second))
		var one [1]byte
		var readErr error
		for readErr == nil {
			_, readErr = conn.Read(one[:])
		}
		_ = conn.Close()
	case <-time.After(time.Second):
		t.Fatal("server did not observe connection")
	}
}
