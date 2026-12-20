package ssh

import (
	"errors"
	"os"
	"path/filepath"
	"time"
)

const (
	askpassHelperEnv = "TERMINAL_USE_ASKPASS_HELPER"
	askpassSocketEnv = "TERMINAL_USE_ASKPASS_SOCKET"
	askpassNonceEnv  = "TERMINAL_USE_ASKPASS_NONCE"
	askpassTargetEnv = "TERMINAL_USE_ASKPASS_TARGET"
	askpassPurpose   = "ssh-password"
)

var ErrAskpassUnsupported = errors.New("automatic SSH password authentication is unavailable on this platform")

// HelperExecutable returns the fixed executable that owns the private
// askpass entrypoint. SSH_ASKPASS must point at terminal-use itself, never at
// the OpenSSH client.
func HelperExecutable() (string, error) {
	executable, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Abs(executable)
}

// IsAskpassHelperProcess recognizes the argv shape OpenSSH uses for the
// private helper entrypoint. The broker environment is validated separately.
func IsAskpassHelperProcess() bool {
	return os.Getenv(askpassHelperEnv) == "1" && len(os.Args) == 2
}

type askpassState interface {
	env(executable string) map[string]string
	close() error
}

// AskpassBroker is a one-connection password delivery boundary. The password
// is kept by the platform implementation and is never part of this type's
// exported state, argv, or environment.
type AskpassBroker struct{ state askpassState }

func NewAskpassBroker(password, target string, ttl time.Duration) (*AskpassBroker, error) {
	if password == "" || target == "" || ttl <= 0 {
		return nil, errors.New("invalid askpass broker parameters")
	}
	state, err := newPlatformAskpass(password, target, askpassPurpose, ttl)
	if err != nil {
		return nil, err
	}
	return &AskpassBroker{state: state}, nil
}

func (b *AskpassBroker) Env(helperExecutable string) map[string]string {
	if b == nil || b.state == nil {
		return nil
	}
	return b.state.env(helperExecutable)
}

func (b *AskpassBroker) Close() error {
	if b == nil || b.state == nil {
		return nil
	}
	return b.state.close()
}

// RunAskpassHelper is called by the main executable only in its private
// helper mode. The helper prints either the broker response or nothing.
func RunAskpassHelper() error { return runPlatformAskpassHelper() }
