package attach

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"regexp"
	"sort"
	"strconv"

	"github.com/Microsoft/go-winio"
	xterm "github.com/charmbracelet/x/term"
	"golang.org/x/sys/windows"
)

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

func dialAttach(ctx context.Context, path string) (net.Conn, error) {
	return winio.DialPipeContext(ctx, path)
}

func enterClientConsole(inputTTY, outputTTY bool) (restore func() error, result error) {
	inputFD, outputFD := os.Stdin.Fd(), os.Stdout.Fd()
	var cleanups []func() error
	defer func() {
		if result != nil {
			result = errors.Join(result, runConsoleCleanups(cleanups))
			return
		}
		restore = func() error { return runConsoleCleanups(cleanups) }
	}()
	if inputTTY {
		inputCP, err := windows.GetConsoleCP()
		if err != nil {
			return nil, err
		}
		if err = windows.SetConsoleCP(65001); err != nil {
			return nil, err
		}
		cleanups = append(cleanups, func() error { return windows.SetConsoleCP(inputCP) })
		inputState, err := xterm.MakeRaw(inputFD)
		if err != nil {
			return nil, err
		}
		cleanups = append(cleanups, func() error { return xterm.Restore(inputFD, inputState) })
	}
	if outputTTY {
		var outputMode uint32
		if err := windows.GetConsoleMode(windows.Handle(outputFD), &outputMode); err != nil {
			return nil, err
		}
		outputCP, err := windows.GetConsoleOutputCP()
		if err != nil {
			return nil, err
		}
		if err = windows.SetConsoleOutputCP(65001); err != nil {
			return nil, err
		}
		cleanups = append(cleanups, func() error { return windows.SetConsoleOutputCP(outputCP) })
		if err = windows.SetConsoleMode(windows.Handle(outputFD), outputMode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING|windows.ENABLE_PROCESSED_OUTPUT); err != nil {
			return nil, err
		}
		cleanups = append(cleanups, func() error { return windows.SetConsoleMode(windows.Handle(outputFD), outputMode) })
	}
	return nil, nil
}

func runConsoleCleanups(cleanups []func() error) error {
	var err error
	for i := len(cleanups) - 1; i >= 0; i-- {
		err = errors.Join(err, cleanups[i]())
	}
	return err
}

func resizeEvents() (<-chan os.Signal, func()) {
	return nil, func() {}
}

func readClientInput(_ context.Context, file *os.File, buf []byte) (int, error) {
	return file.Read(buf)
}

func waitClientInput(<-chan struct{}) {}

func isExpectedDisconnect(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) || errors.Is(err, windows.ERROR_BROKEN_PIPE)
}
