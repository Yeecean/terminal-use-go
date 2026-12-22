//go:build windows

package terminalwin

import (
	"errors"
	"strings"
	"testing"
)

func TestStopProcessRecordsKillErrorBeforeClosingPTY(t *testing.T) {
	for _, tc := range []struct {
		name     string
		killErr  error
		wantText string
	}{
		{
			name: "no kill error",
		},
		{
			name:     "kill failed",
			killErr:  errors.New("kill failed"),
			wantText: "terminate process: kill failed",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var order []string
			var recorded error
			closed := false
			recordStopErrorBeforeClose(
				tc.killErr,
				func(err error) {
					recorded = err
					order = append(order, "record")
				},
				func() error {
					closed = true
					order = append(order, "close")
					return errors.New("pty close failed")
				},
			)
			if tc.wantText == "" {
				if recorded != nil {
					t.Fatalf("unexpected recorded error: %v", recorded)
				}
				if strings.Join(order, ",") != "close" {
					t.Fatalf("order = %v, want close", order)
				}
			} else {
				if recorded == nil {
					t.Fatal("kill error was not recorded")
				}
				if !strings.Contains(recorded.Error(), tc.wantText) {
					t.Fatalf("recorded error = %q, want text %q", recorded, tc.wantText)
				}
				if strings.Join(order, ",") != "record,close" {
					t.Fatalf("order = %v, want record,close", order)
				}
			}
			if !closed {
				t.Fatal("PTY was not closed")
			}
		})
	}
}
