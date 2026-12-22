//go:build linux

package mcplinux

import (
	"fmt"
	"strings"
)

// DefaultExecutableName returns the Linux binary name.
func DefaultExecutableName() string {
	return "terminal-use"
}

// AttachShellName names the shell used in the human attach hint.
func AttachShellName() string {
	return "a POSIX shell"
}

// AttachQuote quotes a POSIX shell argument.
func AttachQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

// AttachCommand builds the POSIX attach command.
func AttachCommand(exe string, id int, path string) string {
	return fmt.Sprintf("%s attach %d --socket %s", AttachQuote(exe), id, AttachQuote(path))
}
