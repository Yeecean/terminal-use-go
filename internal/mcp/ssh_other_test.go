//go:build !windows

package mcp

import (
	"os"
	"testing"
)

func restrictPrivateFile(t *testing.T, path string) {
	t.Helper()
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
}
