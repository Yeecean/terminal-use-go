//go:build linux

package ssh

import (
	"testing"
	"time"
)

func TestAskpassEnvUsesFixedHelperExecutable(t *testing.T) {
	broker, err := NewAskpassBroker("synthetic-password", "operator@127.0.0.1", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	env := broker.Env("/opt/terminal use/terminal-use")
	if got := env["SSH_ASKPASS"]; got != "/opt/terminal use/terminal-use" {
		t.Fatalf("SSH_ASKPASS = %q, want fixed terminal-use helper", got)
	}
	if got := env["SSH_ASKPASS_REQUIRE"]; got != "force" {
		t.Fatalf("SSH_ASKPASS_REQUIRE = %q, want force", got)
	}
	if got := env[askpassSocketEnv]; got == "" {
		t.Fatal("askpass socket was not provisioned")
	}
	if err := broker.Close(); err != nil {
		t.Fatal(err)
	}
}
