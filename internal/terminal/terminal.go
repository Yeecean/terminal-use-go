package terminal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"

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

// Terminal owns a process, its PTY and its VT screen.
type Terminal struct {
	*terminalPlatform
	cmd         *exec.Cmd
	stream      *streamBackend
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
	return startCommand(cmd, config.Cols, config.Rows, config.Scrollback, config.Theme, config.Command != nil)
}

func startCommand(cmd *exec.Cmd, cols, rows, scrollback int, theme string, isCommand bool) (*Terminal, error) {
	platform, err := startPlatform(cmd, cols, rows)
	if err != nil {
		return nil, err
	}
	screen := vt.NewEmulator(cols, rows)
	screen.SetScrollbackMaxLines(scrollback)
	t := &Terminal{terminalPlatform: platform, cmd: cmd, emu: screen, activity: make(chan struct{}), isCommand: isCommand, theme: theme, scrollback: scrollback, writes: make(chan writeRequest, 256), stopWrites: make(chan struct{}), readDone: make(chan struct{}), processDone: make(chan struct{}), writerDone: make(chan struct{}), done: make(chan struct{})}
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
	defer func() {
		if t.stream == nil {
			t.recordError(t.closeOutput())
		}
	}()
	buf := make([]byte, 32*1024)
	for {
		var n int
		var err error
		if t.stream != nil {
			n, err = t.stream.reader.Read(buf)
		} else {
			n, err = t.readOutput(buf)
		}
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
			if !t.normalReadError(err) {
				t.recordError(fmt.Errorf("read PTY: %w", err))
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
				if t.stream != nil {
					n, err = t.stream.writer.Write(req.data)
				} else {
					n, err = t.writePTY(req.data)
				}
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

// Resize changes the PTY and VT together. Zero preserves that dimension.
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
	if t.stream != nil {
		if t.stream.resize == nil {
			return errors.New("stream resize is unavailable")
		}
		if err := t.stream.resize(cols, rows); err != nil {
			return err
		}
	} else if err := t.resizePTY(cols, rows); err != nil {
		return err
	}
	t.mu.Lock()
	t.emu.Resize(cols, rows)
	t.mu.Unlock()
	return nil
}

func (t *Terminal) waitLoop() {
	code := -1
	var err error
	if t.stream != nil {
		code, err = t.stream.wait()
	} else {
		err = t.waitProcess()
		if t.cmd.ProcessState != nil {
			code = t.cmd.ProcessState.ExitCode()
		}
	}
	close(t.processDone)
	var exit *exec.ExitError
	if t.stream == nil && errors.As(err, &exit) {
		err = nil
	}
	if t.stream == nil {
		_ = t.afterProcessExit()
	}
	if timeout := t.outputDrainTimeout(); t.stream != nil || timeout > 0 {
		if t.stream != nil {
			timeout = 500 * time.Millisecond
		}
		timer := time.NewTimer(timeout)
		select {
		case <-t.readDone:
			timer.Stop()
		case <-timer.C:
			if t.stream != nil {
				_ = t.stream.Close()
			} else {
				t.recordError(t.closeOutput())
			}
			<-t.readDone
		}
	} else {
		<-t.readDone
	}
	close(t.stopWrites)
	<-t.writerDone
	if t.stream != nil {
		_ = t.stream.Close()
	} else {
		_ = t.closePTY()
	}
	t.mu.Lock()
	var ptyErr error
	if t.stream == nil {
		ptyErr = t.ptyErr
	}
	t.result = Result{ExitCode: code, Err: errors.Join(err, t.ioErr, ptyErr)}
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

// Wait returns only after exit, PTY closure and output drain; cancellation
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
		case <-t.processDone:
			return
		default:
		}
		var err error
		if t.stream != nil {
			err = t.stream.Close()
		} else {
			err = t.stopProcess()
		}
		if err != nil {
			t.recordError(fmt.Errorf("terminate process: %w", err))
		}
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

func (t *Terminal) PID() int {
	if t.cmd == nil || t.cmd.Process == nil {
		return 0
	}
	return t.cmd.Process.Pid
}

func (t *Terminal) Size() (int, int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.emu.Width(), t.emu.Height()
}
