package session

import (
	"context"
	"errors"
	"os"
	"reflect"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"github.com/charmbracelet/x/xpty"
	"golang.org/x/sys/windows"
	"terminal-use-go/internal/terminal"
)

type resourceHandleEntry struct {
	handle                             windows.Handle
	handleCount, pointerCount          uintptr
	access, kind, attributes, reserved uint32
}

func processResources() (map[uintptr]bool, map[uint32]int, error) {
	for attempt := 0; attempt < 5; attempt++ {
		words := make([]uintptr, 4096<<attempt)
		var size uint32
		err := windows.NtQueryInformationProcess(windows.CurrentProcess(), windows.ProcessHandleInformation, unsafe.Pointer(&words[0]), uint32(len(words))*uint32(unsafe.Sizeof(uintptr(0))), &size)
		if errors.Is(err, windows.STATUS_INFO_LENGTH_MISMATCH) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		stride := unsafe.Sizeof(resourceHandleEntry{}) / unsafe.Sizeof(uintptr(0))
		if words[0] > uintptr(len(words)-2)/stride {
			return nil, nil, errors.New("invalid handle table")
		}
		pipes := make(map[uintptr]bool)
		processes := make(map[uint32]int)
		for _, entry := range unsafe.Slice((*resourceHandleEntry)(unsafe.Pointer(&words[2])), int(words[0])) {
			if id, err := windows.GetProcessId(entry.handle); err == nil {
				processes[id]++
			}
			if kind, err := windows.GetFileType(entry.handle); err == nil && kind == windows.FILE_TYPE_PIPE {
				pipes[uintptr(entry.handle)] = true
			}
		}
		return pipes, processes, nil
	}
	return nil, nil, errors.New("handle table grew during query")
}

func TestSessionResourceCleanup(t *testing.T) {
	for _, mode := range []string{"exit", "reset", "destroy", "shutdown"} {
		t.Run(mode, func(t *testing.T) {
			for round := 0; round < 3; round++ {
				baselineGoroutines := runtime.NumGoroutine()
				m, err := New(Options{})
				if err != nil {
					t.Fatal(err)
				}
				s, err := m.Create(context.Background(), terminal.Config{Shell: "cmd.exe"}, "resource-check")
				if err != nil {
					t.Fatal(err)
				}
				old, err := s.View()
				if err != nil {
					t.Fatal(err)
				}
				func() {
					defer old.Close()
					defer m.Close()
					waitContains(t, old, ">")
					// Inspect only the five handles owned by this terminal, not
					// unrelated pipes that the process may open or retain.
					platField := reflect.ValueOf(old).Elem().FieldByName("plat")
					plat := reflect.NewAt(platField.Type(), unsafe.Pointer(platField.UnsafeAddr())).Elem().Interface().(interface {
						PTY() *xpty.ConPty
						OutputFile() *os.File
					})
					pty, output := plat.PTY(), plat.OutputFile()
					owned := map[uintptr]bool{pty.InPipeReadFd(): true, pty.InPipeWriteFd(): true, pty.OutPipeReadFd(): true, pty.OutPipeWriteFd(): true, output.Fd(): true}
					after, processes, err := processResources()
					if err != nil {
						t.Fatal(err)
					}
					if processes[uint32(old.PID())] != 1 || len(owned) != 5 {
						t.Fatalf("round %d: process handles=%d owned pipes=%d", round, processes[uint32(old.PID())], len(owned))
					}
					for h := range owned {
						if !after[h] {
							t.Fatalf("owned pipe %d absent before cleanup", h)
						}
					}

					switch mode {
					case "exit":
						err = s.Use(context.Background(), func(term *terminal.Terminal) error { return term.TypeText(context.Background(), "exit\n") })
						if err == nil {
							waitExit(t, old)
						}
					case "reset":
						err = s.HardReset(context.Background(), ResetOverrides{})
					case "destroy":
						err = m.Destroy(s.ID())
					case "shutdown":
						err = m.Close()
					}
					if err != nil {
						t.Fatal(err)
					}
					select {
					case <-old.Done():
					default:
						t.Fatal("terminal goroutines not finished")
					}
					remaining, processes, err := processResources()
					if err != nil {
						t.Fatal(err)
					}
					open := 0
					for h := range owned {
						if remaining[h] {
							open++
						}
					}
					if processes[uint32(old.PID())] != 0 || open != 0 {
						t.Fatalf("round %d: retained process handles=%d pipes=%d", round, processes[uint32(old.PID())], open)
					}
					if err = m.Close(); err != nil {
						t.Fatal(err)
					}
					deadline := time.Now().Add(3 * time.Second)
					for runtime.NumGoroutine() > baselineGoroutines && time.Now().Before(deadline) {
						time.Sleep(10 * time.Millisecond)
					}
					if got := runtime.NumGoroutine(); got > baselineGoroutines {
						t.Fatalf("round %d: goroutines %d -> %d", round, baselineGoroutines, got)
					}
					t.Logf("round %d: process 1->0, pipes %d->0, goroutines %d->%d", round, len(owned), baselineGoroutines, runtime.NumGoroutine())
				}()
			}
		})
	}
}
