package attach

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"regexp"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/Microsoft/go-winio"
	xterm "github.com/charmbracelet/x/term"
	"golang.org/x/sys/windows"
)

const restoreModes = "\x1b[?1000l\x1b[?1002l\x1b[?1003l\x1b[?1006l\x1b[?2004l\x1b[?1l\x1b>\x1b[0m\x1b[?25h"

var altToggle = regexp.MustCompile(`\x1b\[\?(?:1049|1047|47)([hl])`)
var pipeName = regexp.MustCompile(`^terminal-use-([0-9]+)-([0-9]+)$`)

// FindPipes discovers live server pipes with the requested session id.
func FindPipes(id int) ([]string, error) {
	const root = `\\.\pipe\`
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, entry := range entries {
		match := pipeName.FindStringSubmatch(entry.Name())
		if len(match) == 3 {
			n, e := strconv.Atoi(match[2])
			if e == nil && n == id {
				paths = append(paths, root+entry.Name())
			}
		}
	}
	sort.Strings(paths)
	return paths, nil
}

// RunClient connects the human console to a session until Ctrl+] or disconnect.
func RunClient(ctx context.Context, path string, id int, resize bool) (result error) {
	conn, err := winio.DialPipeContext(ctx, path)
	if err != nil {
		return err
	}
	defer conn.Close()
	inputFD, outputFD := os.Stdin.Fd(), os.Stdout.Fd()
	inputTTY, outputTTY := xterm.IsTerminal(inputFD), xterm.IsTerminal(outputFD)
	var inputState *xterm.State
	var outputMode uint32
	var inputCP, outputCP uint32
	if inputTTY {
		inputCP, err = windows.GetConsoleCP()
		if err != nil {
			return err
		}
		if err = windows.SetConsoleCP(65001); err != nil {
			return err
		}
		defer func() { result = errors.Join(result, windows.SetConsoleCP(inputCP)) }()
		inputState, err = xterm.MakeRaw(inputFD)
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, xterm.Restore(inputFD, inputState)) }()
	}
	if outputTTY {
		if err = windows.GetConsoleMode(windows.Handle(outputFD), &outputMode); err != nil {
			return err
		}
		outputCP, err = windows.GetConsoleOutputCP()
		if err != nil {
			return err
		}
		if err = windows.SetConsoleOutputCP(65001); err != nil {
			return err
		}
		defer func() { result = errors.Join(result, windows.SetConsoleOutputCP(outputCP)) }()
		if err = windows.SetConsoleMode(windows.Handle(outputFD), outputMode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING|windows.ENABLE_PROCESSED_OUTPUT); err != nil {
			return err
		}
		defer func() { result = errors.Join(result, windows.SetConsoleMode(windows.Handle(outputFD), outputMode)) }()
	}
	var alt bool
	var tail []byte
	defer func() {
		if outputTTY {
			if alt {
				_, _ = io.WriteString(os.Stdout, "\x1b[?1049l")
			}
			_, _ = io.WriteString(os.Stdout, restoreModes)
		}
	}()
	fmt.Fprintf(os.Stderr, "[terminal-use] attached to session %d via %s. Press Ctrl+] to detach.\n", id, path)
	clientCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var writeMu sync.Mutex
	send := func(kind byte, data []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		if err := conn.SetWriteDeadline(time.Now().Add(writeTimeout)); err != nil {
			return err
		}
		return WriteFrame(conn, kind, data)
	}
	if resize && outputTTY {
		if err = sendConsoleSize(outputFD, send); err != nil {
			return err
		}
	}
	resizeDone := make(chan struct{})
	go func() {
		defer close(resizeDone)
		if !resize || !outputTTY {
			return
		}
		lastCols, lastRows, _ := xterm.GetSize(outputFD)
		ticker := time.NewTicker(200 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-clientCtx.Done():
				return
			case <-ticker.C:
				cols, rows, e := xterm.GetSize(outputFD)
				if e == nil && (cols != lastCols || rows != lastRows) {
					lastCols, lastRows = cols, rows
					if send(Resize, []byte(fmt.Sprintf("%d,%d", cols, rows))) != nil {
						cancel()
						_ = conn.Close()
						return
					}
				}
			}
		}
	}()
	defer func() { cancel(); <-resizeDone }()
	inputDone := make(chan error, 1)
	go func() {
		buf := make([]byte, 32*1024)
		for {
			n, e := os.Stdin.Read(buf)
			if n > 0 {
				data := buf[:n]
				index := bytes.IndexByte(data, 0x1d)
				if index >= 0 {
					if index > 0 {
						if err := send(Data, data[:index]); err != nil {
							inputDone <- err
							cancel()
							_ = conn.Close()
							return
						}
					}
					e = send(Detach, nil)
					inputDone <- e
					cancel()
					_ = conn.Close()
					return
				}
				if err := send(Data, data); err != nil {
					inputDone <- err
					cancel()
					_ = conn.Close()
					return
				}
			}
			if e != nil {
				if errors.Is(e, io.EOF) {
					_ = send(Detach, nil)
					e = nil
				}
				inputDone <- e
				cancel()
				_ = conn.Close()
				return
			}
		}
	}()
	go func() { <-clientCtx.Done(); _ = conn.Close() }()
	for {
		frame, e := ReadFrame(conn)
		if e != nil {
			select {
			case inputErr := <-inputDone:
				return inputErr
			default:
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if errors.Is(e, io.EOF) || errors.Is(e, net.ErrClosed) || errors.Is(e, windows.ERROR_BROKEN_PIPE) {
				break
			}
			return e
		}
		if frame.Type == Detach {
			break
		}
		if frame.Type != Data {
			return errors.New("unexpected server frame")
		}
		if e = writeAll(os.Stdout, frame.Payload); e != nil {
			return e
		}
		combined := append(tail, frame.Payload...)
		for _, match := range altToggle.FindAllSubmatch(combined, -1) {
			alt = string(match[1]) == "h"
		}
		if len(combined) > 16 {
			combined = combined[len(combined)-16:]
		}
		tail = append(tail[:0], combined...)
	}
	fmt.Fprintln(os.Stderr, "\n[terminal-use] detached.")
	return nil
}
func sendConsoleSize(fd uintptr, send func(byte, []byte) error) error {
	cols, rows, err := xterm.GetSize(fd)
	if err != nil {
		return err
	}
	return send(Resize, []byte(fmt.Sprintf("%d,%d", cols, rows)))
}
