//go:build !windows

package main

import (
	"fmt"
	"time"
)

// Historical Unix branch: the probe targets Windows, these keep it compiling.
func rawInput() (func(), error) { return nil, fmt.Errorf("Windows console required") }

func readReply(time.Duration) ([]byte, error) { return nil, fmt.Errorf("Windows console required") }

func handleCount() (uint32, error) { return 0, fmt.Errorf("handle count unavailable") }

func countSessionHandles(*term) (sessionHandles, error) {
	return sessionHandles{}, fmt.Errorf("Windows process handles required")
}

func sshCommand(string, []string) string { return "" }

func expectedReadEnd(err error) bool { return err != nil }
