//go:build !windows

package mcp

import (
	"fmt"
	"strings"
)

func defaultExecutableName() string {
	return "terminal-use"
}

func attachShellName() string {
	return "a POSIX shell"
}

func attachQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

func attachCommand(exe string, id int, path string) string {
	return fmt.Sprintf("%s attach %d --socket %s", attachQuote(exe), id, attachQuote(path))
}
