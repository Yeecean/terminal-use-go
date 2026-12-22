package terminal

import (
	"errors"
	"io"
	"os/exec"
	"sync"

	"tuios.dev/vt"
)

// ProcessSpec starts one executable directly. Args are passed to the process
// without shell parsing. It is intended for trusted internal launchers.
type ProcessSpec struct {
	Executable  string
	Args        []string
	Cwd         string
	Env         map[string]string
	Cols, Rows  int
	Scrollback  int
	Theme       string
	Interactive bool
}

// StreamSpec describes an interactive terminal whose transport is owned by a
// library instead of an OS child process. It is used by managed SSH backends;
// the terminal still owns the VT screen, input serialization, resize calls,
// output subscriptions, and lifecycle visible to Session Manager.
type StreamSpec struct {
	Reader     io.Reader
	Writer     io.Writer
	Close      func() error
	Wait       func() (int, error)
	Resize     func(cols, rows int) error
	Cols, Rows int
	Scrollback int
	Theme      string
}

type streamBackend struct {
	reader    io.Reader
	writer    io.Writer
	close     func() error
	wait      func() (int, error)
	resize    func(int, int) error
	closeOnce sync.Once
	closeErr  error
}

func (s *streamBackend) Close() error {
	s.closeOnce.Do(func() {
		if s.close != nil {
			s.closeErr = s.close()
		}
	})
	return s.closeErr
}

// StartProcessSpec starts a PTY-backed process from a fixed executable and
// argv. In particular, it does not use Config.Command or a platform shell.
func StartProcessSpec(spec ProcessSpec) (*Terminal, error) {
	if spec.Executable == "" {
		return nil, errors.New("process executable is required")
	}
	env, err := childEnv(spec.Env)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(spec.Executable, append([]string(nil), spec.Args...)...)
	cmd.Dir = spec.Cwd
	cmd.Env = env
	return startCommand(cmd, spec.Cols, spec.Rows, spec.Scrollback, spec.Theme, !spec.Interactive)
}

// StartStream creates the same VT-backed Terminal used for a process PTY, but
// routes its bytes through the supplied stream. The stream callbacks must be
// safe to call from the terminal lifecycle goroutines.
func StartStream(spec StreamSpec) (*Terminal, error) {
	if spec.Reader == nil || spec.Writer == nil || spec.Close == nil || spec.Wait == nil {
		return nil, errors.New("stream reader, writer, close, and wait are required")
	}
	if spec.Cols == 0 {
		spec.Cols = 120
	}
	if spec.Rows == 0 {
		spec.Rows = 30
	}
	if spec.Scrollback == 0 {
		spec.Scrollback = 5000
	}
	if spec.Cols < 1 || spec.Cols > 1000 || spec.Rows < 1 || spec.Rows > 1000 {
		return nil, errors.New("terminal dimensions must be between 1 and 1000")
	}
	if spec.Scrollback < 100 || spec.Scrollback > 50000 {
		return nil, errors.New("scrollback must be between 100 and 50000")
	}
	if _, _, err := themePalette(spec.Theme); err != nil {
		return nil, err
	}
	screen := vt.NewEmulator(spec.Cols, spec.Rows)
	screen.SetScrollbackMaxLines(spec.Scrollback)
	t := &Terminal{
		terminalPlatform: &terminalPlatform{}, emu: screen,
		stream:   &streamBackend{reader: spec.Reader, writer: spec.Writer, close: spec.Close, wait: spec.Wait, resize: spec.Resize},
		activity: make(chan struct{}), theme: spec.Theme, scrollback: spec.Scrollback,
		writes: make(chan writeRequest, 256), stopWrites: make(chan struct{}),
		readDone: make(chan struct{}), processDone: make(chan struct{}),
		writerDone: make(chan struct{}), done: make(chan struct{}),
	}
	go t.readLoop()
	go t.writeLoop()
	go t.waitLoop()
	return t, nil
}
