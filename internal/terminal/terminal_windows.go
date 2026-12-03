package terminal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/charmbracelet/x/xpty"
	"golang.org/x/sys/windows"
	"tuios.dev/vt"
)

var ErrClosed = errors.New("terminal has exited")

type Result struct {
	ExitCode int
	Err      error
}

type writeRequest struct {
	ctx  context.Context
	data []byte
	done chan error
}

// Terminal owns a Windows process, its ConPTY, and its VT screen.
type Terminal struct {
	pty         *xpty.ConPty
	cmd         *exec.Cmd
	output      *os.File
	mu          sync.Mutex
	emu         *vt.Emulator
	activity    chan struct{}
	lastOutput  time.Time
	outputBytes uint64
	subscribers map[*OutputSubscription]struct{}
	isCommand   bool
	theme       string
	scrollback  int
	ioErr       error
	result      Result
	writes      chan writeRequest
	stopWrites  chan struct{}
	readDone    chan struct{}
	processDone chan struct{}
	writerDone  chan struct{}
	done        chan struct{}
	closeOnce   sync.Once
	ptyOnce     sync.Once
	ptyMu       sync.Mutex
	ptyClosed   bool
	ptyErr      error
}

func Start(config Config) (*Terminal, error) {
	if config.Cols == 0 {
		config.Cols = 120
	}
	if config.Rows == 0 {
		config.Rows = 30
	}
	if config.Scrollback == 0 {
		config.Scrollback = 5000
	}
	if config.Cols < 1 || config.Cols > 1000 || config.Rows < 1 || config.Rows > 1000 {
		return nil, errors.New("terminal dimensions must be between 1 and 1000")
	}
	if config.Scrollback < 100 || config.Scrollback > 50000 {
		return nil, errors.New("scrollback must be between 100 and 50000")
	}
	if _, _, err := themePalette(config.Theme); err != nil {
		return nil, err
	}
	cmd, err := commandFor(config)
	if err != nil {
		return nil, err
	}
	pty, err := StartProcess(cmd, config.Cols, config.Rows)
	if err != nil {
		return nil, err
	}
	var readHandle windows.Handle
	err = windows.DuplicateHandle(windows.CurrentProcess(), windows.Handle(pty.OutPipeReadFd()), windows.CurrentProcess(), &readHandle, 0, false, windows.DUPLICATE_SAME_ACCESS)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = xpty.WaitProcess(context.Background(), cmd)
		return nil, errors.Join(fmt.Errorf("duplicate output pipe: %w", err), closeWithDrain(pty))
	}
	screen := vt.NewEmulator(config.Cols, config.Rows)
	screen.SetScrollbackMaxLines(config.Scrollback)
	t := &Terminal{pty: pty, cmd: cmd, output: os.NewFile(uintptr(readHandle), "conpty-output"), emu: screen, activity: make(chan struct{}), isCommand: config.Command != nil, theme: config.Theme, scrollback: config.Scrollback, writes: make(chan writeRequest, 256), stopWrites: make(chan struct{}), readDone: make(chan struct{}), processDone: make(chan struct{}), writerDone: make(chan struct{}), done: make(chan struct{})}
	go t.readLoop()
	go t.writeLoop()
	go t.waitLoop()
	return t, nil
}

func (t *Terminal) recordError(err error) {
	if err == nil {
		return
	}
	t.mu.Lock()
	t.ioErr = errors.Join(t.ioErr, err)
	t.mu.Unlock()
}

func (t *Terminal) readLoop() {
	defer close(t.readDone)
	defer func() { t.recordError(t.output.Close()) }()
	buf := make([]byte, 32*1024)
	for {
		n, err := t.output.Read(buf)
		if n > 0 {
			t.mu.Lock()
			_, feedErr := t.emu.Write(buf[:n])
			t.lastOutput = time.Now()
			t.outputBytes += uint64(n)
			t.publishOutputLocked(buf[:n])
			close(t.activity)
			t.activity = make(chan struct{})
			response := t.emu.TakeResponses()
			t.mu.Unlock()
			t.recordError(feedErr)
			if len(response) > 0 {
				select {
				case t.writes <- writeRequest{ctx: context.Background(), data: response}:
				case <-t.stopWrites:
				default:
					t.recordError(errors.New("terminal response queue full"))
					go t.Close()
				}
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, windows.ERROR_BROKEN_PIPE) {
				t.recordError(fmt.Errorf("read ConPTY: %w", err))
			}
			return
		}
	}
}

func (t *Terminal) writeLoop() {
	defer close(t.writerDone)
	for {
		select {
		case <-t.stopWrites:
			return
		case req := <-t.writes:
			err := req.ctx.Err()
			if err == nil {
				var n int
				n, err = t.pty.Write(req.data)
				if err == nil && n != len(req.data) {
					err = io.ErrShortWrite
				}
			}
			if req.done != nil {
				req.done <- err
			} else if err != nil && !errors.Is(err, ErrClosed) {
				t.recordError(fmt.Errorf("write terminal response: %w", err))
			}
		}
	}
}

func (t *Terminal) closePTY() {
	t.ptyOnce.Do(func() {
		t.ptyMu.Lock()
		defer t.ptyMu.Unlock()
		t.ptyClosed = true
		t.ptyErr = t.pty.Close()
	})
}

// Resize changes the ConPTY and VT together. Zero preserves that dimension.
func (t *Terminal) Resize(cols, rows int) error {
	t.ptyMu.Lock()
	defer t.ptyMu.Unlock()
	if t.ptyClosed {
		return ErrClosed
	}
	t.mu.Lock()
	if cols == 0 {
		cols = t.emu.Width()
	}
	if rows == 0 {
		rows = t.emu.Height()
	}
	t.mu.Unlock()
	if cols < 1 || cols > 1000 || rows < 1 || rows > 1000 {
		return errors.New("terminal dimensions must be between 1 and 1000")
	}
	if err := t.pty.Resize(cols, rows); err != nil {
		return err
	}
	t.mu.Lock()
	t.emu.Resize(cols, rows)
	t.mu.Unlock()
	return nil
}

func (t *Terminal) waitLoop() {
	err := xpty.WaitProcess(context.Background(), t.cmd)
	close(t.processDone)
	code := -1
	if t.cmd.ProcessState != nil {
		code = t.cmd.ProcessState.ExitCode()
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		err = nil
	}
	t.closePTY()
	<-t.readDone
	close(t.stopWrites)
	<-t.writerDone
	t.mu.Lock()
	t.result = Result{ExitCode: code, Err: errors.Join(err, t.ioErr, t.ptyErr)}
	t.mu.Unlock()
	close(t.done)
}

// Write serializes input with VT replies. Cancellation does not stop the process.
func (t *Terminal) Write(ctx context.Context, data []byte) error {
	if ctx == nil {
		return errors.New("context is required")
	}
	req := writeRequest{ctx: ctx, data: append([]byte(nil), data...), done: make(chan error, 1)}
	select {
	case <-t.done:
		return ErrClosed
	case <-t.stopWrites:
		return ErrClosed
	case <-ctx.Done():
		return ctx.Err()
	case t.writes <- req:
	}
	select {
	case err := <-req.done:
		return err
	case <-t.stopWrites:
		return ErrClosed
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Wait returns only after exit, ConPTY closure and output drain; cancellation
// ends this wait without terminating the terminal.
func (t *Terminal) Wait(ctx context.Context) (Result, error) {
	if ctx == nil {
		return Result{}, errors.New("context is required")
	}
	select {
	case <-ctx.Done():
		return Result{}, ctx.Err()
	case <-t.done:
		t.mu.Lock()
		defer t.mu.Unlock()
		return t.result, nil
	}
}

// Close terminates an active process and waits until its output is drained.
func (t *Terminal) Close() error {
	t.closeOnce.Do(func() {
		select {
		case <-t.done:
			return
		default:
		}
		if err := t.cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			if errors.Is(err, syscall.EINVAL) {
				<-t.processDone
				if t.cmd.ProcessState != nil {
					err = nil
				}
			}
			if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
				select {
				case <-t.processDone:
					if t.cmd.ProcessState != nil {
						err = nil
					}
				case <-time.After(time.Second):
				}
			}
			if err != nil {
				t.recordError(fmt.Errorf("terminate process: %w", err))
			}
		}
		t.closePTY()
	})
	<-t.done
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.result.Err
}

// Screen returns an independent copy of visible text lines.
func (t *Terminal) Screen() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	lines := make([]string, t.emu.Height())
	for y := range lines {
		var b strings.Builder
		for x := 0; x < t.emu.Width(); x++ {
			if c := t.emu.CellAt(x, y); c != nil {
				if c.Content == "" && c.Width != 0 {
					b.WriteByte(' ')
				} else {
					b.WriteString(c.Content)
				}
			}
		}
		lines[y] = strings.TrimRight(b.String(), " ")
	}
	return lines
}

// Done closes after the process is reaped and its output has been drained.
func (t *Terminal) Done() <-chan struct{} { return t.done }

// Activity returns a channel closed by the next parsed PTY output batch.
func (t *Terminal) Activity() <-chan struct{} {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.activity
}

func (t *Terminal) IsCommand() bool { return t.isCommand }

func (t *Terminal) PID() int { return t.cmd.Process.Pid }

func (t *Terminal) Size() (int, int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.emu.Width(), t.emu.Height()
}
