//go:build windows

package ssh

import "time"

func newPlatformAskpass(string, string, string, time.Duration) (askpassState, error) {
	return nil, ErrAskpassUnsupported
}

func runPlatformAskpassHelper() error { return ErrAskpassUnsupported }
