package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"terminal-use-go/internal/attach"
	"terminal-use-go/internal/session"
	sshpkg "terminal-use-go/internal/ssh"
	"terminal-use-go/internal/terminal"
)

func newSSHTestServer(t *testing.T) *Server {
	t.Helper()
	manager, err := session.New(session.Options{})
	if err != nil {
		t.Fatal(err)
	}
	hub := attach.NewHub(manager)
	t.Cleanup(func() {
		hub.Close()
		_ = manager.Close()
	})
	server, err := New(manager, terminal.Config{Cols: 80, Rows: 24, Scrollback: 100}, hub)
	if err != nil {
		t.Fatal(err)
	}
	return server
}

func writeSSHConfig(t *testing.T) string {
	return writeSSHConfigHosts(t, true)
}

func writeSSHConfigHosts(t *testing.T, includePassword bool) string {
	t.Helper()
	dir := t.TempDir()
	configPath := filepath.Join(dir, "ssh-config.json")
	known := filepath.Join(dir, "known-hosts")
	identity := filepath.Join(dir, "private-key")
	knownJSON, _ := json.Marshal(known)
	identityJSON, _ := json.Marshal(identity)
	passwordEntry := ""
	if includePassword {
		passwordEntry = `,
		"password":{"hostname":"password.example","username":"operator","known_hosts_file":` + string(knownJSON) + `,"auth":{"type":"password","password_ref":"pw","automatic":true}}`
	}
	data := `{"version":1,"hosts":{
		"manual":{"hostname":"manual.example","username":"operator","known_hosts_file":` + string(knownJSON) + `,"auth":{"type":"interactive"}},
		"agent":{"hostname":"agent.example","username":"operator","known_hosts_file":` + string(knownJSON) + `,"auth":{"type":"agent"}},
		"key":{"hostname":"key.example","username":"operator","known_hosts_file":` + string(knownJSON) + `,"auth":{"type":"key","identity_file":` + string(identityJSON) + `}}` + passwordEntry + `
	}}`
	if err := os.WriteFile(configPath, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return configPath
}

func writeSSHCredentials(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if runtime.GOOS != "windows" {
		if err := os.Chmod(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, "credentials.json")
	if err := os.WriteFile(path, []byte(`{"version":1,"passwords":{"pw":"synthetic-password"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	restrictPrivateFile(t, path)
	return path
}

func TestConfigureSSHKeepsBaselineWithoutConfig(t *testing.T) {
	server := newSSHTestServer(t)
	if got := len(server.tools); got != 13 {
		t.Fatalf("baseline tool count = %d, want 13", got)
	}
	if err := ConfigureSSH(server, "", ""); err != nil {
		t.Fatal(err)
	}
	if got := len(server.tools); got != 13 {
		t.Fatalf("tool count after empty config = %d, want 13", got)
	}
}

func TestConfigureSSHRegistersToolsAndSupportsPasswordConfiguration(t *testing.T) {
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("OpenSSH client unavailable")
	}
	server := newSSHTestServer(t)
	if runtime.GOOS == "linux" || runtime.GOOS == "windows" {
		if err := ConfigureSSH(server, writeSSHConfig(t), "", writeSSHCredentials(t)); err != nil {
			t.Fatal(err)
		}
	} else {
		if err := ConfigureSSH(newSSHTestServer(t), writeSSHConfig(t), "", writeSSHCredentials(t)); !errors.Is(err, sshpkg.ErrUnsupportedPlatform) {
			t.Fatalf("non-Linux/non-Windows credentials error = %v, want ErrUnsupportedPlatform", err)
		}
		if err := ConfigureSSH(server, writeSSHConfigHosts(t, false), ""); err != nil {
			t.Fatal(err)
		}
	}
	if got := len(server.tools); got != 17 {
		t.Fatalf("configured tool count = %d, want 17", got)
	}
	for _, name := range []string{"ssh_hosts", "ssh_connect", "ssh_list", "ssh_disconnect"} {
		if server.tools[name] == nil {
			t.Fatalf("missing tool %q", name)
		}
	}

	state := newSSHTestState(t, server, writeSSHConfig(t))
	_, hosts, err := state.hosts(context.Background(), nil, struct{}{})
	if err != nil {
		t.Fatal(err)
	}
	if len(hosts.Hosts) != 4 || hosts.Hosts[0].Alias != "agent" || hosts.Hosts[3].Alias != "password" {
		t.Fatalf("hosts = %#v, want sorted aliases", hosts.Hosts)
	}
	raw, _ := json.Marshal(hosts)
	if strings.Contains(string(raw), "private key") || strings.Contains(string(raw), "known hosts") || strings.Contains(string(raw), "password_ref") {
		t.Fatalf("host result leaked configuration detail: %s", raw)
	}

	spec, err := state.launchSpec(state.config.Hosts["password"])
	if err != nil {
		t.Fatal(err)
	}
	if !containsArg(spec.Args, "PreferredAuthentications=password") || !spec.Interactive {
		t.Fatalf("password launch spec = %#v", spec)
	}
}

func TestConfigureSSHRequiresCredentialsForAutomaticPassword(t *testing.T) {
	server := newSSHTestServer(t)
	if err := ConfigureSSH(server, writeSSHConfig(t), ""); err == nil || !strings.Contains(err.Error(), "--ssh-credentials") {
		t.Fatalf("missing credentials error = %v", err)
	}
}

func TestSSHLaunchSpecSupportsKeyAgentAndInteractive(t *testing.T) {
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("OpenSSH client unavailable")
	}
	server := newSSHTestServer(t)
	state := newSSHTestState(t, server, writeSSHConfig(t))
	t.Setenv("SSH_AUTH_SOCK", filepath.Join(t.TempDir(), "agent.sock"))
	for _, alias := range []string{"key", "agent", "manual"} {
		t.Run(alias, func(t *testing.T) {
			spec, err := state.launchSpec(state.config.Hosts[alias])
			if err != nil {
				t.Fatal(err)
			}
			if !spec.Interactive || spec.Executable == "" || len(spec.Args) == 0 {
				t.Fatalf("launch spec = %#v", spec)
			}
			for _, arg := range spec.Args {
				if strings.Contains(arg, "password") {
					t.Fatalf("launch args contain password material: %#v", spec.Args)
				}
			}
		})
	}
}

func TestConfigureSSHEnablesAliasOnlyWithSeparateOpenSSHConfig(t *testing.T) {
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("OpenSSH client unavailable")
	}
	dir := t.TempDir()
	managedPath := filepath.Join(dir, "managed.json")
	knownPath := filepath.Join(dir, "known_hosts")
	knownJSON, _ := json.Marshal(knownPath)
	openPath := filepath.Join(dir, "openssh.conf")
	managed := `{"version":1,"hosts":{"via-alias":{"ssh_config_alias":"lab-via-jump","known_hosts_file":` + string(knownJSON) + `,"auth":{"type":"interactive"},"server_alive_interval_seconds":0,"server_alive_count_max":0}}}`
	if err := os.WriteFile(managedPath, []byte(managed), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(openPath, []byte("Host lab-via-jump\n  HostName 192.0.2.20\n  User operator\n"), 0600); err != nil {
		t.Fatal(err)
	}
	without := newSSHTestServer(t)
	if err := ConfigureSSH(without, managedPath, ""); err == nil || !strings.Contains(err.Error(), "--ssh-open-config") {
		t.Fatalf("alias without OpenSSH config error = %v", err)
	}
	with := newSSHTestServer(t)
	if err := ConfigureSSH(with, managedPath, openPath); err != nil {
		t.Fatal(err)
	}
	if len(with.tools) != 17 {
		t.Fatalf("tool count with alias config = %d, want 17", len(with.tools))
	}
	cfg, err := sshpkg.LoadConfig(managedPath)
	if err != nil {
		t.Fatal(err)
	}
	exe, err := exec.LookPath("ssh")
	if err != nil {
		t.Fatal(err)
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		t.Fatal(err)
	}
	launcher, err := sshpkg.NewLauncher(exe, openPath)
	if err != nil {
		t.Fatal(err)
	}
	state := &sshServer{config: cfg, launcher: launcher, executable: exe, cols: 80, rows: 24, scrollback: 100, theme: "dark"}
	spec, err := state.launchSpec(cfg.Hosts["via-alias"])
	if err != nil {
		t.Fatal(err)
	}
	if !containsArg(spec.Args, "-F") || !containsArg(spec.Args, openPath) || spec.Args[len(spec.Args)-1] != "lab-via-jump" {
		t.Fatalf("alias launch argv = %#v", spec.Args)
	}
	if !containsArg(spec.Args, "ServerAliveInterval=0") || !containsArg(spec.Args, "ServerAliveCountMax=0") {
		t.Fatalf("alias server alive argv = %#v", spec.Args)
	}
}

func newSSHTestState(t *testing.T, server *Server, configPath string) *sshServer {
	t.Helper()
	cfg, err := sshpkg.LoadConfig(configPath)
	if err != nil {
		t.Fatal(err)
	}
	exe, err := exec.LookPath("ssh")
	if err != nil {
		t.Skip("OpenSSH client unavailable")
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		t.Fatal(err)
	}
	launcher, err := sshpkg.NewLauncher(exe)
	if err != nil {
		t.Fatal(err)
	}
	return &sshServer{manager: server.sessions, hub: server.attach, config: cfg, launcher: launcher, executable: exe, helperExecutable: exe, cols: 80, rows: 24, scrollback: 100, theme: "dark", entries: map[int]sshEntry{}, byAlias: map[string]int{}}
}

func containsArg(args []string, want string) bool {
	for _, arg := range args {
		if arg == want {
			return true
		}
	}
	return false
}
