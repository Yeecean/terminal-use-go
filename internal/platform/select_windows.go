//go:build windows

package platform

import (
	"os/exec"
	"time"

	"terminal-use-go/WINDOWS/amd64/src/attachwin"
	"terminal-use-go/WINDOWS/amd64/src/mcpwin"
	"terminal-use-go/WINDOWS/amd64/src/sshwin"
	"terminal-use-go/WINDOWS/amd64/src/terminalwin"
)

func init() {
	NewTerminal = func(cmd *exec.Cmd, cols, rows int) (Terminal, error) {
		return terminalwin.New(cmd, cols, rows)
	}
	TerminalDefaultShell = terminalwin.DefaultShell
	TerminalCommandArgs = terminalwin.CommandArgs
	TerminalFonts = terminalwin.Fonts

	AttachPipePath = attachwin.PipePath
	AttachFindPipes = attachwin.FindPipes
	AttachListenLocal = attachwin.ListenLocal
	AttachDial = attachwin.Dial
	AttachEnterClientConsole = attachwin.EnterClientConsole
	AttachResizeEvents = attachwin.ResizeEvents
	AttachReadClientInput = attachwin.ReadClientInput
	AttachWaitClientInput = attachwin.WaitClientInput
	AttachIsExpectedDisconnect = attachwin.IsExpectedDisconnect

	SSHNewAskpass = func(password, target, purpose string, ttl time.Duration) (Askpass, error) {
		return sshwin.New(password, target, purpose, ttl)
	}
	SSHRunAskpassHelper = sshwin.RunHelper
	SSHCheckPrivateFile = sshwin.CheckPrivateFile
	SSHReadPrivateFile = sshwin.ReadPrivateFile

	MCPDefaultExecutableName = mcpwin.DefaultExecutableName
	MCPAttachShellName = mcpwin.AttachShellName
	MCPAttachCommand = mcpwin.AttachCommand

	CLIDefaultShellHelp = terminalwin.DefaultShellHelp()
	CLIAttachEndpointName = attachwin.EndpointName()
	CLIAttachEndpointPlural = attachwin.EndpointPlural()

}
