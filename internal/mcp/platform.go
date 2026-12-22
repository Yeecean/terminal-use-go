package mcp

import "terminal-use-go/internal/platform"

func defaultExecutableName() string { return platform.MCPDefaultExecutableName() }

func attachShellName() string { return platform.MCPAttachShellName() }

func attachCommand(exe string, id int, path string) string {
	return platform.MCPAttachCommand(exe, id, path)
}
