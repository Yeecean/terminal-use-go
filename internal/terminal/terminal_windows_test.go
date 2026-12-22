package terminal

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"terminal-use-go/WINDOWS/amd64/src/terminalwin"
	"tuios.dev/vt"
)

func windowsPlatformForTest(t *testing.T, term *Terminal) *terminalwin.Platform {
	t.Helper()
	p, ok := term.plat.(*terminalwin.Platform)
	if !ok {
		t.Fatalf("terminal platform is %T, want *terminalwin.Platform", term.plat)
	}
	return p
}

func TestTerminalFinalOutput(t *testing.T) {
	cmd := `(for /L %i in (1,1,3000) do @echo long-output-%i) & echo FINAL-MARKER-42 & exit /b 3`
	term, err := Start(Config{Shell: "cmd.exe", Command: &cmd, Cols: 100, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = term.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	result, err := term.Wait(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 3 || result.Err != nil {
		t.Fatalf("result=%+v", result)
	}
	screen := strings.Join(term.Screen(), "\n")
	if !strings.Contains(screen, "long-output-3000") {
		t.Fatalf("missing final bulk output: %q", screen)
	}
	if !strings.Contains(screen, "FINAL-MARKER-42") {
		t.Fatalf("missing final line after exit: %q", screen)
	}
	if err := term.SoftReset(ctx); !errors.Is(err, ErrClosed) {
		t.Fatalf("reset after exit=%v", err)
	}
	if err := term.Write(ctx, []byte("x")); !errors.Is(err, ErrClosed) {
		t.Fatalf("write after exit=%v", err)
	}
	if err := term.Close(); err != nil {
		t.Fatal(err)
	}
	if err := term.Close(); err != nil {
		t.Fatal(err)
	}
}

func waitScreen(t *testing.T, term *Terminal, marker string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		for _, line := range term.Screen() {
			if strings.TrimSpace(line) == marker {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("missing %s on screen: %q", marker, term.Screen())
}

func TestTerminalInteractiveAndCancellation(t *testing.T) {
	term, err := Start(Config{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = term.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = term.Wait(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled wait=%v", err)
	}
	if err = term.Write(context.Background(), []byte("$p1value = 6 * 7; Write-Output ('p1-first-' + $p1value)\r")); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, term, "p1-first-42")
	if err = term.Write(context.Background(), []byte("Write-Output ('p1-second-' + $p1value)\r")); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, term, "p1-second-42")
	if err = term.Close(); err != nil {
		t.Fatal(err)
	}
	if err = term.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestTerminalStartValidation(t *testing.T) {
	for _, cfg := range []Config{{Cols: 1001}, {Rows: -1}, {Scrollback: 99}, {Cwd: `Z:\terminal-use-does-not-exist`}} {
		term, err := Start(cfg)
		if term != nil {
			_ = term.Close()
		}
		if err == nil {
			t.Errorf("accepted config %+v", cfg)
		}
	}
}

func TestVTQueryHelper(t *testing.T) {
	if os.Getenv("P1_VT_QUERY_HELPER") != "1" {
		return
	}
	h := windows.Handle(os.Stdin.Fd())
	var mode uint32
	if windows.GetConsoleMode(h, &mode) != nil {
		os.Exit(11)
	}
	raw := (mode &^ uint32(windows.ENABLE_LINE_INPUT|windows.ENABLE_ECHO_INPUT|windows.ENABLE_PROCESSED_INPUT|windows.ENABLE_MOUSE_INPUT)) | windows.ENABLE_VIRTUAL_TERMINAL_INPUT
	if windows.SetConsoleMode(h, raw) != nil {
		os.Exit(12)
	}
	if _, err := os.Stdout.WriteString("\x1b[>q"); err != nil {
		os.Exit(13)
	}
	reply := make(chan []byte, 1)
	go func() {
		buf := make([]byte, len("\x1bP>|"+vt.XTVersionName()+"\x1b\\"))
		if _, err := io.ReadFull(os.Stdin, buf); err != nil {
			reply <- nil
			return
		}
		reply <- buf
	}()
	select {
	case got := <-reply:
		_ = windows.SetConsoleMode(h, mode)
		if !bytes.Equal(got, []byte("\x1bP>|"+vt.XTVersionName()+"\x1b\\")) {
			os.Exit(14)
		}
		fmt.Println("p1-query-reply-ok")
		os.Exit(0)
	case <-time.After(4 * time.Second):
		os.Exit(15)
	}
}

func TestTerminalVTReply(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := fmt.Sprintf("& '%s' '-test.run=TestVTQueryHelper'", strings.ReplaceAll(exe, "'", "''"))
	term, err := Start(Config{Command: &command, Env: map[string]string{"P1_VT_QUERY_HELPER": "1"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = term.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	result, err := term.Wait(ctx)
	if err != nil || result.ExitCode != 0 || result.Err != nil {
		t.Fatalf("query result=%+v error=%v screen=%q", result, err, term.Screen())
	}
	if !strings.Contains(strings.Join(term.Screen(), "\n"), "p1-query-reply-ok") {
		t.Fatalf("query marker missing: %q", term.Screen())
	}
}

type handleEntry struct {
	handle                             windows.Handle
	handleCount, pointerCount          uintptr
	access, kind, attributes, reserved uint32
}

func sessionHandles(term *Terminal, pipes []uintptr) (int, int, error) {
	var size uint32
	current := windows.CurrentProcess()
	for attempt := 0; attempt < 4; attempt++ {
		words := make([]uintptr, 4096<<attempt)
		err := windows.NtQueryInformationProcess(current, windows.ProcessHandleInformation, unsafe.Pointer(&words[0]), uint32(len(words))*uint32(unsafe.Sizeof(uintptr(0))), &size)
		if errors.Is(err, windows.STATUS_INFO_LENGTH_MISMATCH) {
			continue
		}
		if err != nil {
			return 0, 0, err
		}
		stride := unsafe.Sizeof(handleEntry{}) / unsafe.Sizeof(uintptr(0))
		if words[0] > uintptr(len(words)-2)/stride {
			return 0, 0, errors.New("invalid handle table length")
		}
		entries := unsafe.Slice((*handleEntry)(unsafe.Pointer(&words[2])), int(words[0]))
		processes, openedPipes := 0, 0
		for _, entry := range entries {
			if id, err := windows.GetProcessId(entry.handle); err == nil && id == uint32(term.PID()) {
				processes++
			}
			for _, pipe := range pipes {
				if uintptr(entry.handle) == pipe {
					if kind, err := windows.GetFileType(entry.handle); err == nil && kind == windows.FILE_TYPE_PIPE {
						openedPipes++
					}
					break
				}
			}
		}
		return processes, openedPipes, nil
	}
	return 0, 0, errors.New("handle table grew during query")
}

func TestTerminalReleasesOwnedHandles(t *testing.T) {
	for i := 0; i < 6; i++ {
		term, err := Start(Config{Shell: "cmd.exe"})
		if err != nil {
			t.Fatal(err)
		}
		plat := windowsPlatformForTest(t, term)
		pipes := []uintptr{plat.PTY().InPipeReadFd(), plat.PTY().InPipeWriteFd(), plat.PTY().OutPipeReadFd(), plat.PTY().OutPipeWriteFd(), plat.OutputFile().Fd()}
		p, b, err := sessionHandles(term, pipes)
		if err != nil {
			_ = term.Close()
			t.Fatal(err)
		}
		if p != 1 || b != 5 {
			_ = term.Close()
			t.Fatalf("round %d before close: process=%d pipes=%d", i, p, b)
		}
		if err := term.Close(); err != nil {
			t.Fatal(err)
		}
		p, b, err = sessionHandles(term, pipes)
		if err != nil {
			t.Fatal(err)
		}
		if p != 0 || b != 0 {
			t.Fatalf("round %d after close: process=%d pipes=%d", i, p, b)
		}
	}
}
func TestRetainedProcessHandleIsDetected(t *testing.T) {
	term, err := Start(Config{Shell: "cmd.exe"})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	held, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(term.PID()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if held != 0 {
			_ = windows.CloseHandle(held)
		}
	}()
	if err = term.Close(); err != nil {
		t.Fatal(err)
	}
	count, _, err := sessionHandles(term, nil)
	if err != nil || count != 1 {
		t.Fatalf("retained process count=%d err=%v", count, err)
	}
	if err = windows.CloseHandle(held); err != nil {
		t.Fatal(err)
	}
	held = 0
	count, _, err = sessionHandles(term, nil)
	if err != nil || count != 0 {
		t.Fatalf("released process count=%d err=%v", count, err)
	}
}
func TestTerminalResize(t *testing.T) {
	term, err := Start(Config{Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = term.Close() })
	report := func(label string) {
		t.Helper()
		input := fmt.Sprintf("Write-Output ('P1-%s-' + [Console]::WindowWidth + 'x' + [Console]::WindowHeight)\r", label)
		if err := term.Write(context.Background(), []byte(input)); err != nil {
			t.Fatal(err)
		}
	}
	report("before")
	waitScreen(t, term, "P1-before-80x24")
	if err := term.Resize(100, 20); err != nil {
		t.Fatal(err)
	}
	report("both")
	waitScreen(t, term, "P1-both-100x20")
	if err := term.Resize(0, 25); err != nil {
		t.Fatal(err)
	}
	report("height")
	waitScreen(t, term, "P1-height-100x25")
	term.mu.Lock()
	width, height := term.emu.Width(), term.emu.Height()
	term.mu.Unlock()
	if width != 100 || height != 25 {
		t.Fatalf("VT size=%dx%d", width, height)
	}
	if got := len(term.Screen()); got != 25 {
		t.Fatalf("VT rows=%d", got)
	}
	if err := term.Resize(1001, 0); err == nil {
		t.Fatal("accepted invalid size")
	}
	report("valid")
	waitScreen(t, term, "P1-valid-100x25")
	if err := term.Close(); err != nil {
		t.Fatal(err)
	}
	if err := term.Resize(80, 24); !errors.Is(err, ErrClosed) {
		t.Fatalf("resize after close=%v", err)
	}
}
func TestResizeDuringClose(t *testing.T) {
	term, err := Start(Config{Shell: "cmd.exe"})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		for i := 0; i < 40; i++ {
			if err := term.Resize(80+i%2, 24); err != nil {
				if errors.Is(err, ErrClosed) {
					done <- nil
				} else {
					done <- err
				}
				return
			}
		}
		done <- nil
	}()
	if err := term.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
func TestCloseWhileCommandExits(t *testing.T) {
	for i := 0; i < 40; i++ {
		command := `exit /b 0`
		term, err := Start(Config{Shell: "cmd.exe", Command: &command})
		if err != nil {
			t.Fatal(err)
		}
		if i%2 == 0 {
			time.Sleep(15 * time.Millisecond)
		}
		if err := term.Close(); err != nil {
			t.Fatalf("round %d close: %v", i, err)
		}
		if err := term.Close(); err != nil {
			t.Fatalf("round %d repeat: %v", i, err)
		}
	}
}
func TestCloseAfterProcessReaped(t *testing.T) {
	command := `exit /b 0`
	term, err := Start(Config{Shell: "cmd.exe", Command: &command})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-term.processDone:
	case <-time.After(10 * time.Second):
		_ = term.Close()
		t.Fatal("process wait did not finish")
	}
	if err := term.Close(); err != nil {
		t.Fatalf("close after reap: %v", err)
	}
}
func TestCloseReportsLiveAccessDenied(t *testing.T) {
	if os.Getenv("P1_INJECT_ACCESS_DENIED") != "1" {
		t.Skip("requires access-denied overlay")
	}
	term, err := Start(Config{Shell: "cmd.exe"})
	if err != nil {
		t.Fatal(err)
	}
	err = term.Close()
	if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		t.Fatalf("live termination error=%v", err)
	}
}
