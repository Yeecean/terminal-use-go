package attach

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/charmbracelet/x/xpty"
	"golang.org/x/sys/unix"
)

func TestRunClientCtrlDetachAndRawModeRestore(t *testing.T) {
	if os.Getenv("TERMINAL_USE_ATTACH_HELPER") == "1" {
		runAttachClientHelper(t)
		return
	}
	setupAttachRuntime(t)
	path := PipePath(os.Getpid(), 61)
	listener, err := ListenLocal(path)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	accepted := make(chan net.Conn, 1)
	acceptErr := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			acceptErr <- err
			return
		}
		accepted <- conn
	}()

	terminal, err := xpty.NewUnixPty(80, 24)
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(os.Args[0], "-test.run=^TestRunClientCtrlDetachAndRawModeRestore$")
	command.Env = append(os.Environ(),
		"TERMINAL_USE_ATTACH_HELPER=1",
		"TERMINAL_USE_ATTACH_PATH="+path,
	)
	if err = terminal.Start(command); err != nil {
		_ = terminal.Close()
		t.Fatal(err)
	}
	finished := false
	t.Cleanup(func() {
		if !finished && command.Process != nil {
			_ = command.Process.Kill()
			_ = command.Wait()
		}
		_ = terminal.Close()
	})

	var conn net.Conn
	select {
	case err = <-acceptErr:
		t.Fatal(err)
	case conn = <-accepted:
	case <-time.After(5 * time.Second):
		t.Fatal("client did not connect")
	}
	serverResult := make(chan error, 1)
	go func() {
		defer conn.Close()
		serverResult <- serveAttachClientTest(conn)
	}()

	output := make(chan string, 64)
	go func() {
		buffer := make([]byte, 4096)
		for {
			n, err := terminal.Read(buffer)
			if n > 0 {
				output <- string(buffer[:n])
			}
			if err != nil {
				close(output)
				return
			}
		}
	}()
	waitForOutput(t, output, "SERVER_READY")
	if _, err = terminal.Write([]byte("abc")); err != nil {
		t.Fatal(err)
	}
	waitForOutput(t, output, "ECHO_ABC")
	if err = terminal.Resize(100, 30); err != nil {
		t.Fatal(err)
	}
	if err = command.Process.Signal(syscall.SIGWINCH); err != nil {
		t.Fatal(err)
	}
	waitForOutput(t, output, "RESIZE_OK")
	if _, err = terminal.Write([]byte{0x1d}); err != nil {
		t.Fatal(err)
	}
	seen := waitForOutput(t, output, "RAW_RESTORED")
	if !strings.Contains(seen, "[terminal-use] detached.") {
		t.Fatalf("clean detach did not report detached: %q", seen)
	}
	if err = command.Wait(); err != nil {
		t.Fatal(err)
	}
	finished = true
	if err = <-serverResult; err != nil {
		t.Fatal(err)
	}
}

func TestRunClientReleasesInputAfterServerDetach(t *testing.T) {
	setupAttachRuntime(t)
	path := PipePath(os.Getpid(), 62)
	listener, err := ListenLocal(path)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	accepted := make(chan net.Conn, 1)
	acceptErr := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			acceptErr <- err
			return
		}
		accepted <- conn
	}()

	input, inputWriter := replaceClientConsole(t)

	serverReady := make(chan error, 1)
	go func() {
		select {
		case err := <-acceptErr:
			serverReady <- err
		case conn := <-accepted:
			_ = conn.SetWriteDeadline(time.Now().Add(3 * time.Second))
			err := WriteFrame(conn, Detach, nil)
			_ = conn.Close()
			serverReady <- err
		case <-time.After(3 * time.Second):
			serverReady <- fmt.Errorf("client did not connect")
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := RunClient(ctx, path, 62, false); err != nil {
		t.Fatal(err)
	}
	if err := <-serverReady; err != nil {
		t.Fatal(err)
	}

	if _, err := inputWriter.Write([]byte{'x'}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	unblock := time.AfterFunc(300*time.Millisecond, func() { _ = input.Close() })
	var buffer [1]byte
	n, err := input.Read(buffer[:])
	unblock.Stop()
	if err != nil || n != 1 || buffer[0] != 'x' {
		t.Fatalf("input reader still active after RunClient returned: n=%d byte=%q err=%v", n, buffer[:n], err)
	}
}

func TestRunClientContextCancelBoundsBlockedInput(t *testing.T) {
	setupAttachRuntime(t)
	path := PipePath(os.Getpid(), 63)
	listener, err := ListenLocal(path)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	accepted := make(chan net.Conn, 1)
	acceptErr := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			acceptErr <- err
			return
		}
		accepted <- conn
	}()

	replaceClientConsole(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- RunClient(ctx, path, 63, false) }()

	var server net.Conn
	select {
	case err := <-acceptErr:
		t.Fatal(err)
	case server = <-accepted:
		defer server.Close()
	case <-time.After(3 * time.Second):
		t.Fatal("client did not connect")
	}
	time.Sleep(50 * time.Millisecond)
	started := time.Now()
	cancel()
	select {
	case err = <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("RunClient error = %v, want context.Canceled", err)
		}
		if elapsed := time.Since(started); elapsed > time.Second {
			t.Fatalf("RunClient cancellation took %s, want at most 1s", elapsed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("RunClient did not unblock canceled input")
	}
}

func replaceClientConsole(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	input, inputWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	oldStdin, oldStdout, oldStderr := os.Stdin, os.Stdout, os.Stderr
	os.Stdin, os.Stdout, os.Stderr = input, null, null
	t.Cleanup(func() {
		os.Stdin, os.Stdout, os.Stderr = oldStdin, oldStdout, oldStderr
		_ = input.Close()
		_ = inputWriter.Close()
		_ = null.Close()
	})
	return input, inputWriter
}

func runAttachClientHelper(t *testing.T) {
	before, err := unix.IoctlGetTermios(int(os.Stdin.Fd()), unix.TCGETS)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err = RunClient(ctx, os.Getenv("TERMINAL_USE_ATTACH_PATH"), 61, true); err != nil {
		t.Fatal(err)
	}
	after, err := unix.IoctlGetTermios(int(os.Stdin.Fd()), unix.TCGETS)
	if err != nil {
		t.Fatal(err)
	}
	if before.Iflag != after.Iflag || before.Oflag != after.Oflag ||
		before.Cflag != after.Cflag || before.Lflag != after.Lflag {
		t.Fatalf("terminal mode was not restored: before=%+v after=%+v", before, after)
	}
	fmt.Fprintln(os.Stdout, "RAW_RESTORED")
}

func serveAttachClientTest(conn net.Conn) error {
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	if err := WriteFrame(conn, Data, []byte("SERVER_READY")); err != nil {
		return err
	}
	var input strings.Builder
	replied := false
	sawSize := false
	sawResize := false
	for {
		frame, err := ReadFrame(conn)
		if err != nil {
			return err
		}
		switch frame.Type {
		case Resize:
			cols, rows, err := ParseResize(frame.Payload)
			if err != nil {
				return err
			}
			if cols != 80 || rows != 24 {
				if cols != 100 || rows != 30 || sawResize {
					return fmt.Errorf("unexpected resize = %dx%d", cols, rows)
				}
				sawResize = true
				if err = WriteFrame(conn, Data, []byte("RESIZE_OK")); err != nil {
					return err
				}
				continue
			}
			sawSize = true
		case Data:
			input.Write(frame.Payload)
			if !replied && strings.Contains(input.String(), "abc") {
				replied = true
				if err = WriteFrame(conn, Data, []byte("ECHO_ABC")); err != nil {
					return err
				}
			}
		case Detach:
			if !sawSize || !sawResize {
				return fmt.Errorf("missing initial resize")
			}
			if input.String() != "abc" {
				return fmt.Errorf("attach input = %q", input.String())
			}
			return nil
		default:
			return fmt.Errorf("unexpected frame type %d", frame.Type)
		}
	}
}

func waitForOutput(t *testing.T, output <-chan string, want string) string {
	t.Helper()
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	var seen strings.Builder
	for {
		select {
		case chunk, ok := <-output:
			if !ok {
				t.Fatalf("output closed before %q; got %q", want, seen.String())
			}
			seen.WriteString(chunk)
			if strings.Contains(seen.String(), want) {
				return seen.String()
			}
		case <-timer.C:
			t.Fatalf("timed out waiting for %q; got %q", want, seen.String())
		}
	}
}
