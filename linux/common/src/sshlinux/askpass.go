//go:build linux

package sshlinux

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"terminal-use-go/internal/ssh/askpassenv"
)

// Broker is the Linux askpass password broker.
type Broker struct {
	listener net.Listener
	dir      string
	socket   string
	nonce    string
	target   string
	purpose  string
	expires  time.Time
	password []byte
	mu       sync.Mutex
	used     bool
	closed   chan struct{}
	wg       sync.WaitGroup
}

type askpassRequest struct {
	Nonce   string `json:"nonce"`
	Target  string `json:"target"`
	Purpose string `json:"purpose"`
	Prompt  string `json:"prompt"`
}

type askpassResponse struct {
	OK       bool   `json:"ok"`
	Password string `json:"password,omitempty"`
	Error    string `json:"error,omitempty"`
}

// New creates a one-connection askpass broker.
func New(password, target, purpose string, ttl time.Duration) (*Broker, error) {
	dir, err := os.MkdirTemp("", "terminal-use-askpass-")
	if err != nil {
		return nil, fmt.Errorf("create askpass directory: %w", err)
	}
	if err := os.Chmod(dir, 0700); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	socket := filepath.Join(dir, "broker.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("create askpass socket: %w", err)
	}
	if err := os.Chmod(socket, 0600); err != nil {
		_ = listener.Close()
		_ = os.RemoveAll(dir)
		return nil, err
	}
	nonceBytes := make([]byte, 24)
	if _, err := rand.Read(nonceBytes); err != nil {
		_ = listener.Close()
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("create askpass nonce: %w", err)
	}
	b := &Broker{listener: listener, dir: dir, socket: socket, nonce: hex.EncodeToString(nonceBytes), target: target, purpose: purpose, expires: time.Now().Add(ttl), password: []byte(password), closed: make(chan struct{})}
	b.wg.Add(1)
	go b.serve()
	return b, nil
}

// Env returns the helper environment for the given fixed executable.
func (b *Broker) Env(helperExecutable string) map[string]string {
	return map[string]string{
		"SSH_ASKPASS":         helperExecutable,
		"SSH_ASKPASS_REQUIRE": "force",
		"LC_ALL":              "C",
		"DISPLAY":             "",
		askpassenv.Helper:     "1",
		askpassenv.Socket:     b.socket,
		askpassenv.Nonce:      b.nonce,
		askpassenv.Target:     b.target,
	}
}

func (b *Broker) serve() {
	defer b.wg.Done()
	for {
		conn, err := b.listener.Accept()
		if err != nil {
			select {
			case <-b.closed:
				return
			default:
			}
			continue
		}
		b.wg.Add(1)
		go func() {
			defer b.wg.Done()
			b.handle(conn)
		}()
	}
}

func (b *Broker) handle(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	var req askpassRequest
	decoder := json.NewDecoder(io.LimitReader(conn, 16<<10))
	err := decoder.Decode(&req)
	response := askpassResponse{OK: false, Error: "request rejected"}
	if err == nil {
		b.mu.Lock()
		now := time.Now()
		valid := !b.used && now.Before(b.expires) && req.Nonce == b.nonce && req.Target == b.target && req.Purpose == b.purpose && req.Prompt == expectedPasswordPrompt(b.target)
		if valid {
			b.used = true
			response = askpassResponse{OK: true, Password: string(b.password)}
		}
		b.mu.Unlock()
	}
	_ = json.NewEncoder(conn).Encode(response)
}

func expectedPasswordPrompt(target string) string {
	// target is username@hostname; OpenSSH uses this exact prompt for normal
	// password authentication. Other prompts are deliberately rejected.
	return target + "'s password:"
}

// Close stops the broker, clears the password and removes its socket.
func (b *Broker) Close() error {
	if b == nil {
		return nil
	}
	select {
	case <-b.closed:
	default:
		close(b.closed)
	}
	err := b.listener.Close()
	b.wg.Wait()
	for i := range b.password {
		b.password[i] = 0
	}
	b.password = nil
	return errors.Join(err, os.RemoveAll(b.dir))
}

// RunHelper is the private helper entrypoint invoked through SSH_ASKPASS.
func RunHelper() error {
	if os.Getenv(askpassenv.Helper) != "1" {
		return errors.New("askpass helper mode is not enabled")
	}
	socket := os.Getenv(askpassenv.Socket)
	nonce := os.Getenv(askpassenv.Nonce)
	target := os.Getenv(askpassenv.Target)
	if socket == "" || nonce == "" || target == "" {
		return errors.New("askpass helper context is incomplete")
	}
	// OpenSSH passes exactly one prompt argument. Reading it from argv avoids
	// accepting data from the PTY or another input stream.
	if len(os.Args) != 2 {
		return errors.New("askpass helper arguments are invalid")
	}
	request := askpassRequest{Nonce: nonce, Target: target, Purpose: askpassenv.Purpose, Prompt: os.Args[1]}
	conn, err := net.DialTimeout("unix", socket, 2*time.Second)
	if err != nil {
		return errors.New("askpass broker is unavailable")
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	if err := json.NewEncoder(conn).Encode(request); err != nil {
		return errors.New("askpass request failed")
	}
	return decodeAskpassResponse(conn)
}

func decodeAskpassResponse(conn net.Conn) error {
	var response askpassResponse
	if err := json.NewDecoder(conn).Decode(&response); err != nil {
		return errors.New("askpass response failed")
	}
	if !response.OK {
		return errors.New("askpass request rejected")
	}
	_, err := io.WriteString(os.Stdout, response.Password)
	return err
}
