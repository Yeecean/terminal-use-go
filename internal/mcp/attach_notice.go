package mcp

import "fmt"

func humanAttachNotice(exe string, id int, path string) string {
	return fmt.Sprintf("FOR THE HUMAN USER (not for you, the agent): if the user wants to look in on this session or type into it from their own terminal alongside you, share this command for them to run in %s:\n    %s\n(They press Ctrl+] to detach. They can pass --resize to make their terminal size override the session's. The attach endpoint survives shell exits and auto-respawns. Do NOT run this command yourself — you already drive this session through the terminal_* tools; the attach command is a separate CLI for the human user.)", attachShellName(), attachCommand(exe, id, path))
}

func attachListLabel(exe string, id int, path string) string {
	return fmt.Sprintf("attach for the human user (%s): %s", attachShellName(), attachCommand(exe, id, path))
}
