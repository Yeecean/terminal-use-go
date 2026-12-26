package main

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	gossh "golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
	"golang.org/x/sys/windows"
)

type localSSHPasswordServer struct {
	listener net.Listener
	signer   gossh.Signer
	password string
	resizes  chan [2]int
	wg       sync.WaitGroup
}

func startLocalSSHPasswordServer(t *testing.T, password string) *localSSHPasswordServer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := gossh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &localSSHPasswordServer{
		listener: ln,
		signer:   signer,
		password: password,
		resizes:  make(chan [2]int, 4),
	}
	s.wg.Add(1)
	go s.serve()
	t.Cleanup(func() {
		_ = s.listener.Close()
		s.wg.Wait()
	})
	return s
}

func (s *localSSHPasswordServer) serve() {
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

func (s *localSSHPasswordServer) handle(raw net.Conn) {
	cfg := &gossh.ServerConfig{
		PasswordCallback: func(meta gossh.ConnMetadata, pw []byte) (*gossh.Permissions, error) {
			if meta.User() == "tester" && string(pw) == s.password {
				return nil, nil
			}
			return nil, errors.New("denied")
		},
	}
	cfg.AddHostKey(s.signer)
	conn, channels, requests, err := gossh.NewServerConn(raw, cfg)
	if err != nil {
		return
	}
	defer conn.Close()
	go gossh.DiscardRequests(requests)
	for chReq := range channels {
		if chReq.ChannelType() != "session" {
			_ = chReq.Reject(gossh.UnknownChannelType, "session required")
			continue
		}
		ch, reqs, err := chReq.Accept()
		if err != nil {
			continue
		}
		go s.handleSession(ch, reqs)
	}
}

func (s *localSSHPasswordServer) handleSession(ch gossh.Channel, reqs <-chan *gossh.Request) {
	defer ch.Close()
	for req := range reqs {
		switch req.Type {
		case "pty-req":
			_ = req.Reply(true, nil)
		case "window-change":
			var size struct{ Cols, Rows, Width, Height uint32 }
			_ = gossh.Unmarshal(req.Payload, &size)
			select {
			case s.resizes <- [2]int{int(size.Cols), int(size.Rows)}:
			default:
			}
			_ = req.Reply(true, nil)
		case "shell":
			_ = req.Reply(true, nil)
			_, _ = ch.Write([]byte("win-ssh-ready\r\n"))
			go func() {
				reader := bufio.NewReader(ch)
				var buf strings.Builder
				flush := func() bool {
					trimmed := strings.TrimSpace(buf.String())
					buf.Reset()
					if trimmed == "exit" {
						_, _ = ch.SendRequest("exit-status", false, gossh.Marshal(struct{ Status uint32 }{0}))
						_ = ch.Close()
						return true
					}
					if trimmed != "" {
						_, _ = fmt.Fprintf(ch, "echo:%s\r\n", trimmed)
					}
					return false
				}
				for {
					b, err := reader.ReadByte()
					if err != nil {
						if buf.Len() > 0 {
							_ = flush()
						}
						return
					}
					if b == '\r' || b == '\n' {
						if flush() {
							return
						}
						continue
					}
					buf.WriteByte(b)
				}
			}()
		default:
			_ = req.Reply(false, nil)
		}
	}
}

func restrictPrivateFileForTest(t *testing.T, path string) {
	t.Helper()
	tokenUser, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sddl := fmt.Sprintf("D:P(A;;FA;;;%s)", tokenUser.User.Sid.String())
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(
		path,
		windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil,
		nil,
		dacl,
		nil,
	); err != nil {
		t.Fatal(err)
	}
}

func TestProductManagedSSHPassword(t *testing.T) {
	const testPassword = "synthetic-win-ssh-secret"
	srv := startLocalSSHPasswordServer(t, testPassword)
	port := srv.listener.Addr().(*net.TCPAddr).Port

	dir := t.TempDir()
	knownHostsPath := filepath.Join(dir, "known_hosts")
	line := knownhosts.Line([]string{fmt.Sprintf("[127.0.0.1]:%d", port)}, srv.signer.PublicKey()) + "\n"
	if err := os.WriteFile(knownHostsPath, []byte(line), 0600); err != nil {
		t.Fatal(err)
	}

	credPath := filepath.Join(dir, "ssh-credentials.json")
	credBytes, _ := json.Marshal(map[string]any{
		"version":   1,
		"passwords": map[string]string{"lab-pw": testPassword},
	})
	if err := os.WriteFile(credPath, credBytes, 0600); err != nil {
		t.Fatal(err)
	}
	restrictPrivateFileForTest(t, credPath)

	cfgPath := filepath.Join(dir, "ssh-config.json")
	cfgBytes, _ := json.Marshal(map[string]any{
		"version": 1,
		"hosts": map[string]any{
			"lab-win": map[string]any{
				"hostname":         "127.0.0.1",
				"port":             port,
				"username":         "tester",
				"known_hosts_file": knownHostsPath,
				"auth": map[string]any{
					"type":         "password",
					"password_ref": "lab-pw",
					"automatic":    true,
				},
			},
		},
	})
	if err := os.WriteFile(cfgPath, cfgBytes, 0600); err != nil {
		t.Fatal(err)
	}

	exe := productExe(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.Command(exe, "--ssh-config", cfgPath, "--ssh-credentials", credPath)
	cmd.Stderr = os.Stderr
	client := sdk.NewClient(&sdk.Implementation{Name: "win-ssh-pw-test", Version: "1"}, nil)
	cs, err := client.Connect(ctx, &sdk.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	tools, err := cs.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 17 {
		t.Fatalf("ListTools: count=%d err=%v", len(tools.Tools), err)
	}

	callRaw := func(name string, args map[string]any) (string, any) {
		t.Helper()
		res, e := cs.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: args})
		if e != nil || res.IsError {
			t.Fatalf("%s failed: err=%v res=%+v", name, e, res)
		}
		var b strings.Builder
		for _, c := range res.Content {
			if tc, ok := c.(*sdk.TextContent); ok {
				b.WriteString(tc.Text)
			}
		}
		return b.String(), res.StructuredContent
	}

	hostsText, _ := callRaw("ssh_hosts", map[string]any{})
	if !strings.Contains(hostsText, "lab-win") {
		t.Fatalf("ssh_hosts missing lab-win: %s", hostsText)
	}
	if strings.Contains(hostsText, testPassword) || strings.Contains(hostsText, knownHostsPath) || strings.Contains(hostsText, credPath) {
		t.Fatalf("ssh_hosts leaked sensitive info: %s", hostsText)
	}

	connectText, _ := callRaw("ssh_connect", map[string]any{"host": "lab-win", "label": "win-pw"})
	var connOut struct {
		SessionID int    `json:"sessionId"`
		Status    string `json:"status"`
		Attach    string `json:"attach"`
	}
	if err := json.Unmarshal([]byte(connectText), &connOut); err != nil {
		t.Fatalf("decode ssh_connect %q: %v", connectText, err)
	}
	if connOut.Status != "connected" || connOut.SessionID < 1 || !strings.Contains(connOut.Attach, `\\.\pipe\terminal-use-`) {
		t.Fatalf("unexpected ssh_connect result: %+v", connOut)
	}
	if strings.Contains(connectText, testPassword) {
		t.Fatalf("ssh_connect leaked password")
	}

	readyText, _ := callRaw("terminal_wait", map[string]any{"sessionId": connOut.SessionID, "pattern": "^win-ssh-ready$", "timeoutMs": 10000})
	if !strings.Contains(readyText, "matched") {
		t.Fatalf("SSH ready banner not matched: %s", readyText)
	}
	callRaw("terminal_type", map[string]any{"sessionId": connOut.SessionID, "text": "ping-42\n"})
	echoText, _ := callRaw("terminal_wait", map[string]any{"sessionId": connOut.SessionID, "pattern": "^echo:ping-42$", "timeoutMs": 10000})
	if !strings.Contains(echoText, "matched") {
		t.Fatalf("SSH echo output not matched: %s", echoText)
	}

	callRaw("terminal_resize", map[string]any{"sessionId": connOut.SessionID, "cols": 100, "rows": 35})
	select {
	case got := <-srv.resizes:
		if got != [2]int{100, 35} {
			t.Fatalf("server resize = %v, want [100 35]", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("SSH server did not receive resize event")
	}

	listText, _ := callRaw("ssh_list", map[string]any{})
	if !strings.Contains(listText, "lab-win") || !strings.Contains(listText, fmt.Sprintf(`"sessionId":%d`, connOut.SessionID)) {
		t.Fatalf("ssh_list missing connected session: %s", listText)
	}

	callRaw("ssh_disconnect", map[string]any{"sessionId": connOut.SessionID})
	listAfter, _ := callRaw("ssh_list", map[string]any{})
	if strings.Contains(listAfter, "lab-win") {
		t.Fatalf("ssh_list still contains disconnected session: %s", listAfter)
	}
}
