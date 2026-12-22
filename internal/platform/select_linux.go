//go:build linux && !android

package platform

import (
	"os/exec"
	"time"

	"terminal-use-go/linux/common/src/attachlinux"
	"terminal-use-go/linux/common/src/mcplinux"
	"terminal-use-go/linux/common/src/sshlinux"
	"terminal-use-go/linux/common/src/terminallinux"
)

func init() {
	NewTerminal = func(cmd *exec.Cmd, cols, rows int) (Terminal, error) {
		return terminallinux.New(cmd, cols, rows)
	}
	TerminalDefaultShell = terminallinux.DefaultShell
	TerminalCommandArgs = terminallinux.CommandArgs
	TerminalFonts = terminallinux.Fonts

	AttachPipePath = attachlinux.PipePath
	AttachFindPipes = attachlinux.FindPipes
	AttachListenLocal = attachlinux.ListenLocal
	AttachDial = attachlinux.Dial
	AttachEnterClientConsole = attachlinux.EnterClientConsole
	AttachResizeEvents = attachlinux.ResizeEvents
	AttachReadClientInput = attachlinux.ReadClientInput
	AttachWaitClientInput = attachlinux.WaitClientInput
	AttachIsExpectedDisconnect = attachlinux.IsExpectedDisconnect

	SSHNewAskpass = func(password, target, purpose string, ttl time.Duration) (Askpass, error) {
		return sshlinux.New(password, target, purpose, ttl)
	}
	SSHRunAskpassHelper = sshlinux.RunHelper

	MCPDefaultExecutableName = mcplinux.DefaultExecutableName
	MCPAttachShellName = mcplinux.AttachShellName
	MCPAttachCommand = mcplinux.AttachCommand

	CLIDefaultShellHelp = terminallinux.DefaultShellHelp()
	CLIAttachEndpointName = attachlinux.EndpointName()
	CLIAttachEndpointPlural = attachlinux.EndpointPlural()

}
