//go:build windows

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unsafe"

	"github.com/charmbracelet/x/xpty"
	"golang.org/x/sys/windows"
)

// rawInput switches the console input handle to byte mode so terminal answers
// written by the host arrive as escape sequences instead of keystrokes.
func rawInput() (func(), error) {
	h := windows.Handle(os.Stdin.Fd())
	var mode uint32
	if err := windows.GetConsoleMode(h, &mode); err != nil {
		return nil, fmt.Errorf("get console mode: %w", err)
	}
	raw := mode &^ uint32(windows.ENABLE_LINE_INPUT|windows.ENABLE_ECHO_INPUT|windows.ENABLE_PROCESSED_INPUT|windows.ENABLE_MOUSE_INPUT)
	raw |= windows.ENABLE_VIRTUAL_TERMINAL_INPUT
	if err := windows.SetConsoleMode(h, raw); err != nil {
		return nil, fmt.Errorf("set console mode: %w", err)
	}
	return func() { _ = windows.SetConsoleMode(h, mode) }, nil
}

func readReply(timeout time.Duration) ([]byte, error) {
	type result struct {
		data []byte
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		var data []byte
		buf := make([]byte, 128)
		for len(data) < 4096 {
			n, err := os.Stdin.Read(buf)
			data = append(data, buf[:n]...)
			if frame := terminalFrame(data); frame != nil {
				ch <- result{frame, nil}
				return
			}
			if err != nil {
				ch <- result{data, err}
				return
			}
		}
		ch <- result{data, fmt.Errorf("reply exceeded 4096 bytes")}
	}()
	select {
	case r := <-ch:
		return r.data, r.err
	case <-time.After(timeout):
		return nil, fmt.Errorf("reply timeout")
	}
}

var procGetProcessHandleCount = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetProcessHandleCount")

func handleCount() (uint32, error) {
	var n uint32
	ok, _, callErr := procGetProcessHandleCount.Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&n)))
	if ok == 0 {
		return 0, callErr
	}
	return n, nil
}

// ProcessHandleInformation returns a two-word header followed by these entries.
type processHandleEntry struct {
	handle                             windows.Handle
	handleCount, pointerCount          uintptr
	access, kind, attributes, reserved uint32
}

func countSessionHandles(t *term) (sessionHandles, error) {
	p, ok := t.pty.(*xpty.ConPty)
	if !ok {
		return sessionHandles{}, fmt.Errorf("expected ConPTY, got %T", t.pty)
	}
	pipes := [...]uintptr{p.InPipeReadFd(), p.InPipeWriteFd(), p.OutPipeReadFd(), p.OutPipeWriteFd()}
	pid := uint32(t.cmd.Process.Pid)
	count, err := handleCount()
	if err != nil {
		return sessionHandles{}, err
	}
	const entryWords = unsafe.Sizeof(processHandleEntry{}) / unsafe.Sizeof(uintptr(0))
	// Leave room for handles opened by the runtime between counting and sampling.
	data := make([]uintptr, 2+(uintptr(count)+32)*entryWords)
	var size uint32
	err = windows.NtQueryInformationProcess(windows.CurrentProcess(), windows.ProcessHandleInformation,
		unsafe.Pointer(&data[0]), uint32(uintptr(len(data))*unsafe.Sizeof(data[0])), &size)
	if err != nil {
		return sessionHandles{}, fmt.Errorf("query process handles: %w", err)
	}
	if data[0] > uintptr(len(data)-2)/entryWords {
		return sessionHandles{}, fmt.Errorf("invalid process handle table size: %d", data[0])
	}
	entries := unsafe.Slice((*processHandleEntry)(unsafe.Pointer(&data[2])), int(data[0]))
	var counts sessionHandles
	for _, entry := range entries {
		if id, err := windows.GetProcessId(entry.handle); err == nil && id == pid {
			counts.processes++
		}
		for _, pipe := range pipes {
			if uintptr(entry.handle) == pipe {
				if kind, err := windows.GetFileType(entry.handle); err == nil && kind == windows.FILE_TYPE_PIPE {
					counts.pipes++
				}
				break
			}
		}
	}
	return counts, nil
}

// Pass one command line so Windows PowerShell preserves quotes inside -o values.
func sshCommand(path string, args []string) string {
	escaped := make([]string, len(args))
	for i, arg := range args {
		escaped[i] = windows.EscapeArg(arg)
	}
	return "Start-Process -NoNewWindow -Wait -FilePath " + psLiteral(path) + " -ArgumentList " + psLiteral(strings.Join(escaped, " "))
}

func expectedReadEnd(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, windows.ERROR_BROKEN_PIPE) || errors.Is(err, windows.ERROR_INVALID_HANDLE) || errors.Is(err, windows.ERROR_OPERATION_ABORTED)
}
