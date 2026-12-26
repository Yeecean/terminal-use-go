package ssh

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func testLauncher(t *testing.T, config ...string) *Launcher {
	t.Helper()
	l, err := NewLauncher(filepath.Join(t.TempDir(), "OpenSSH", "ssh client"), config...)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func directSpec(t *testing.T, mode AuthMode) LaunchSpec {
	t.Helper()
	spec := LaunchSpec{
		Target:                     Target{Hostname: "192.0.2.10", Username: "operator", Port: 22022},
		Auth:                       AuthSpec{Mode: mode},
		KnownHostsFile:             filepath.Join(t.TempDir(), "known hosts"),
		ServerAliveIntervalSeconds: 30,
		ServerAliveCountMax:        3,
		ServerAliveConfigured:      true,
	}
	if mode == AuthKey {
		spec.Auth.IdentityFile = filepath.Join(t.TempDir(), "private key")
	}
	if mode == AuthAgent {
		spec.Auth.AgentSocket = filepath.Join(t.TempDir(), "agent socket")
	}
	return spec
}

func TestBuildKeyUsesOnlyFixedArgv(t *testing.T) {
	l := testLauncher(t)
	spec := directSpec(t, AuthKey)
	args, err := l.BuildArgs(spec)
	if err != nil {
		t.Fatal(err)
	}
	nullConfig := "/dev/null"
	if runtime.GOOS == "windows" {
		nullConfig = "NUL"
	}
	want := []string{
		"-F", nullConfig,
		"-o", "StrictHostKeyChecking=yes",
		"-o", "UserKnownHostsFile=" + spec.KnownHostsFile,
		"-o", "GlobalKnownHostsFile=none",
		"-o", "UpdateHostKeys=no",
		"-o", "ConnectTimeout=20",
		"-o", "ServerAliveInterval=30",
		"-o", "ServerAliveCountMax=3",
		"-tt",
		"-i", spec.Auth.IdentityFile,
		"-o", "IdentitiesOnly=yes",
		"-p", "22022", "-l", "operator", "192.0.2.10",
	}
	if !reflect.DeepEqual(args, want) {
		t.Fatalf("argv = %#v, want %#v", args, want)
	}
	if strings.Contains(strings.Join(args, "\x00"), "ssh ") {
		t.Fatal("argv contains a shell command string")
	}
}

func TestBuildModesAndEnvironmentBoundary(t *testing.T) {
	l := testLauncher(t)
	for _, mode := range []AuthMode{AuthKey, AuthAgent, AuthInteractive} {
		t.Run(string(mode), func(t *testing.T) {
			spec := directSpec(t, mode)
			cmd, err := l.CommandContext(context.Background(), spec)
			if err != nil {
				t.Fatal(err)
			}
			if cmd.Path != l.Executable() || cmd.Env == nil || len(cmd.Env) != 0 {
				t.Fatalf("command boundary = path %q env %#v", cmd.Path, cmd.Env)
			}
			if mode == AuthInteractive && !containsPair(cmd.Args, "-o", "BatchMode=no") {
				t.Fatalf("interactive argv = %#v", cmd.Args)
			}
			if mode == AuthAgent && !containsPairPrefix(cmd.Args, "IdentityAgent=") {
				t.Fatalf("agent argv = %#v", cmd.Args)
			}
		})
	}
}

func TestBuildAliasRequiresTrustedConfigAndRejectsMixing(t *testing.T) {
	known := filepath.Join(t.TempDir(), "known_hosts")
	if _, err := testLauncher(t).BuildArgs(LaunchSpec{Target: Target{Alias: "prod"}, KnownHostsFile: known, Auth: AuthSpec{Mode: AuthAgent}}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("alias without config error = %v, want invalid config", err)
	}
	config := filepath.Join(t.TempDir(), "ssh config with spaces")
	l := testLauncher(t, config)
	args, err := l.BuildArgs(LaunchSpec{Target: Target{Alias: "prod-via-jump"}, KnownHostsFile: known, Auth: AuthSpec{Mode: AuthInteractive}})
	if err != nil {
		t.Fatal(err)
	}
	if !containsPair(args, "-F", config) || args[len(args)-1] != "prod-via-jump" {
		t.Fatalf("alias argv = %#v", args)
	}
	if _, err := l.BuildArgs(LaunchSpec{Target: Target{Alias: "prod", Hostname: "192.0.2.1"}, KnownHostsFile: known, Auth: AuthSpec{Mode: AuthAgent}}); !errors.Is(err, ErrInvalidTarget) {
		t.Fatalf("mixed alias target error = %v", err)
	}
}

func TestValidationClassificationsDoNotEchoValues(t *testing.T) {
	l := testLauncher(t)
	known := filepath.Join(t.TempDir(), "known_hosts")
	cases := []struct {
		name  string
		spec  LaunchSpec
		kind  ErrorKind
		value string
	}{
		{"host option injection", LaunchSpec{Target: Target{Hostname: "-oProxyCommand=bad", Username: "u"}, KnownHostsFile: known, Auth: AuthSpec{Mode: AuthInteractive}}, ErrorInvalidHost, "ProxyCommand"},
		{"username option injection", LaunchSpec{Target: Target{Hostname: "host", Username: "-o"}, KnownHostsFile: known, Auth: AuthSpec{Mode: AuthInteractive}}, ErrorInvalidUsername, "-o"},
		{"port", LaunchSpec{Target: Target{Hostname: "host", Username: "u", Port: 65536}, KnownHostsFile: known, Auth: AuthSpec{Mode: AuthInteractive}}, ErrorInvalidPort, "65536"},
		{"password", LaunchSpec{Target: Target{Hostname: "host", Username: "u"}, KnownHostsFile: known, Auth: AuthSpec{Mode: AuthPassword}}, ErrorPasswordForbidden, "secret"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := l.BuildArgs(tc.spec)
			if KindOf(err) != tc.kind || !errors.Is(err, &Error{Kind: tc.kind}) {
				t.Fatalf("error = %v, kind = %q, want %q", err, KindOf(err), tc.kind)
			}
			if strings.Contains(err.Error(), tc.value) {
				t.Fatalf("error echoed rejected value: %q", err)
			}
		})
	}
}

func TestBuildArgsUsesConfiguredServerAliveValues(t *testing.T) {
	l := testLauncher(t)
	spec := directSpec(t, AuthInteractive)
	spec.ServerAliveIntervalSeconds = 0
	spec.ServerAliveCountMax = 0
	args, err := l.BuildArgs(spec)
	if err != nil {
		t.Fatal(err)
	}
	if !containsPair(args, "-o", "ServerAliveInterval=0") || !containsPair(args, "-o", "ServerAliveCountMax=0") {
		t.Fatalf("zero server alive values were not passed through: %#v", args)
	}
	spec.ServerAliveIntervalSeconds = 45
	spec.ServerAliveCountMax = 7
	args, err = l.BuildArgs(spec)
	if err != nil {
		t.Fatal(err)
	}
	if !containsPair(args, "-o", "ServerAliveInterval=45") || !containsPair(args, "-o", "ServerAliveCountMax=7") {
		t.Fatalf("configured server alive values were not passed through: %#v", args)
	}
}

func TestBuildArgsKeepsServerAliveDefaultsWhenUnset(t *testing.T) {
	l := testLauncher(t)
	spec := LaunchSpec{
		Target:         Target{Hostname: "192.0.2.10", Username: "operator"},
		Auth:           AuthSpec{Mode: AuthInteractive},
		KnownHostsFile: filepath.Join(t.TempDir(), "known_hosts"),
	}
	args, err := l.BuildArgs(spec)
	if err != nil {
		t.Fatal(err)
	}
	if !containsPair(args, "-o", "ServerAliveInterval=30") || !containsPair(args, "-o", "ServerAliveCountMax=3") {
		t.Fatalf("unset server alive values changed defaults: %#v", args)
	}
}

func TestKnownHostsAndKeyPathsAllowSpacesWithoutQuoting(t *testing.T) {
	l := testLauncher(t)
	spec := directSpec(t, AuthKey)
	args, err := l.BuildArgs(spec)
	if err != nil {
		t.Fatal(err)
	}
	if !containsPair(args, "-i", spec.Auth.IdentityFile) || !containsPairPrefix(args, "UserKnownHostsFile=") {
		t.Fatalf("path argv = %#v", args)
	}
	for _, arg := range args {
		if strings.HasPrefix(arg, "\"") || strings.HasSuffix(arg, "\"") {
			t.Fatalf("path was shell-quoted in argv: %q", arg)
		}
	}
}

func containsPair(args []string, key, value string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == key && args[i+1] == value {
			return true
		}
	}
	return false
}

func containsPairPrefix(args []string, prefix string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "-o" && strings.HasPrefix(args[i+1], prefix) {
			return true
		}
	}
	return false
}
