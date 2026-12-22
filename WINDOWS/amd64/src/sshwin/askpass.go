//go:build windows

package sshwin

import (
	"time"

	"terminal-use-go/internal/ssh/askpassenv"
)

// Broker is the unsupported Windows askpass type.
type Broker struct{}

// New reports that automatic askpass authentication is unavailable.
func New(string, string, string, time.Duration) (*Broker, error) {
	return nil, askpassenv.ErrUnsupported
}

// Env is unused on Windows.
func (*Broker) Env(string) map[string]string { return nil }

// Close is unused on Windows.
func (*Broker) Close() error { return nil }

// RunHelper reports that askpass is unavailable.
func RunHelper() error { return askpassenv.ErrUnsupported }
