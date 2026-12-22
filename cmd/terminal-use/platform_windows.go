//go:build windows

package main

func defaultShellHelp() string {
	return "powershell.exe"
}

func attachEndpointName() string {
	return "pipe"
}

func attachEndpointPlural() string {
	return "pipes"
}
