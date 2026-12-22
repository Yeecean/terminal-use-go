//go:build windows

package mcpwin

import (
	"fmt"
	"strings"
)

// DefaultExecutableName returns the Windows binary name.
func DefaultExecutableName() string {
	return "terminal-use.exe"
}

// AttachShellName names the shell used in the human attach hint.
func AttachShellName() string {
	return "PowerShell"
}

// AttachQuote quotes a PowerShell argument.
func AttachQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

// AttachCommand builds the PowerShell attach command.
func AttachCommand(exe string, id int, path string) string {
	return fmt.Sprintf("& %s attach %d --socket %s", AttachQuote(exe), id, AttachQuote(path))
}
