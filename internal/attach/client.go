package attach

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"sync"
	"time"

	xterm "github.com/charmbracelet/x/term"
)

const restoreModes = "\x1b[?1000l\x1b[?1002l\x1b[?1003l\x1b[?1006l\x1b[?2004l\x1b[?1l\x1b>\x1b[0m\x1b[?25h"
const writeTimeout = 5 * time.Second

var altToggle = regexp.MustCompile(`\x1b\[\?(?:1049|1047|47)([hl])`)

// RunClient connects the human console to a session until Ctrl+] or disconnect.
func RunClient(ctx context.Context, path string, id int, resize bool) (result error) {
	conn, err := dialAttach(ctx, path)
	if err != nil {
		return err
	}
	defer conn.Close()
	inputFD, outputFD := os.Stdin.Fd(), os.Stdout.Fd()
	inputTTY, outputTTY := xterm.IsTerminal(inputFD), xterm.IsTerminal(outputFD)
	consoleRestore, err := enterClientConsole(inputTTY, outputTTY)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, consoleRestore()) }()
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
	resizeWake, stopResize := resizeEvents()
	defer stopResize()
	var lastCols, lastRows int
	if resize && outputTTY {
		lastCols, lastRows, err = xterm.GetSize(outputFD)
		if err != nil {
			return err
		}
		if err = send(Resize, []byte(fmt.Sprintf("%d,%d", lastCols, lastRows))); err != nil {
			return err
		}
	}
	resizeDone := make(chan struct{})
	go func() {
		defer close(resizeDone)
		if !resize || !outputTTY {
			return
		}
		var ticker *time.Ticker
		var ticks <-chan time.Time
		if resizeWake == nil {
			ticker = time.NewTicker(200 * time.Millisecond)
			ticks = ticker.C
			defer ticker.Stop()
		}
		for {
			select {
			case <-clientCtx.Done():
				return
			case <-resizeWake:
			case <-ticks:
			}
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
	}()
	defer func() { cancel(); <-resizeDone }()
	inputDone := make(chan error, 1)
	inputStopped := make(chan struct{})
	go func() {
		defer close(inputStopped)
		buf := make([]byte, 32*1024)
		for {
			n, e := readClientInput(clientCtx, os.Stdin, buf)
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
	watcherDone := make(chan struct{})
	go func() {
		defer close(watcherDone)
		<-clientCtx.Done()
		_ = conn.Close()
	}()
	defer func() {
		cancel()
		_ = conn.Close()
		waitClientInput(inputStopped)
		<-watcherDone
	}()
	for {
		frame, e := ReadFrame(conn)
		if e != nil {
			select {
			case inputErr := <-inputDone:
				if inputErr != nil {
					return inputErr
				}
				fmt.Fprintln(os.Stderr, "\n[terminal-use] detached.")
				return nil
			default:
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if isExpectedDisconnect(e) {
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
