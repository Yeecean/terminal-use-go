//go:build !windows

package main

func defaultShellHelp() string {
	return "$SHELL, /bin/bash, or /bin/sh"
}

func attachEndpointName() string {
	return "socket"
}

func attachEndpointPlural() string {
	return "sockets"
}
