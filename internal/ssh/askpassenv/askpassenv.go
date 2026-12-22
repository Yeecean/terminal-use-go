// Package askpassenv holds the private helper environment shared by the
// portable SSH code and the platform askpass implementations.
package askpassenv

import "errors"

const (
	Helper  = "TERMINAL_USE_ASKPASS_HELPER"
	Socket  = "TERMINAL_USE_ASKPASS_SOCKET"
	Nonce   = "TERMINAL_USE_ASKPASS_NONCE"
	Target  = "TERMINAL_USE_ASKPASS_TARGET"
	Purpose = "ssh-password"
)

// ErrUnsupported is returned when the platform has no askpass helper.
var ErrUnsupported = errors.New("automatic SSH password authentication is unavailable on this platform")
