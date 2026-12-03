package main

import (
	"os"
	"testing"
	"time"
)

func TestSessionHandlesDetectRetainedProcess(t *testing.T) {
	s, err := startProgram("cmd.exe", "/d", "/k", "prompt P0-HANDLES$G")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.shutDown() })
	if !s.waitFor([]string{"P0-HANDLES>"}, 10*time.Second) {
		t.Fatal("test child did not start")
	}

	held, err := os.FindProcess(s.cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = held.Release() })
	before, err := countSessionHandles(s)
	if err != nil || before != (sessionHandles{processes: 2, pipes: 4}) {
		t.Fatalf("before close: handles=%+v err=%v", before, err)
	}
	read, exited := s.shutDown()
	if !read || !exited || s.cleanupFailed {
		t.Fatalf("close: reader stopped=%v child exited=%v cleanup failed=%v", read, exited, s.cleanupFailed)
	}
	after, err := countSessionHandles(s)
	if err != nil || after != (sessionHandles{processes: 1}) {
		t.Fatalf("after close: handles=%+v err=%v, want one retained child handle", after, err)
	}
	if err := held.Release(); err != nil {
		t.Fatal(err)
	}
	after, err = countSessionHandles(s)
	if err != nil || after != (sessionHandles{}) {
		t.Fatalf("after release: handles=%+v err=%v", after, err)
	}
}
