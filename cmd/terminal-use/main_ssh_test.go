package main

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestSSHConfigFlagIsVisible(t *testing.T) {
	oldArgs, oldStderr := os.Args, os.Stderr
	defer func() { os.Args, os.Stderr = oldArgs, oldStderr }()
	os.Args = []string{"terminal-use", "--help"}
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = write
	err = run()
	_ = write.Close()
	var output bytes.Buffer
	_, _ = output.ReadFrom(read)
	_ = read.Close()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "-ssh-config") {
		t.Fatalf("help does not describe --ssh-config:\n%s", output.String())
	}
}

func TestSSHConfigFlagRequiresAbsolutePath(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	os.Args = []string{"terminal-use", "--ssh-config", "relative.json"}
	err := run()
	if err == nil || !strings.Contains(err.Error(), "ssh config path must be absolute") {
		t.Fatalf("relative --ssh-config error = %v", err)
	}
}
