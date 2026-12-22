package attach

import (
	"context"
	"net"
	"os"

	"terminal-use-go/internal/platform"
)

// PipePath returns the platform attach endpoint for a session.
func PipePath(pid, id int) string { return platform.AttachPipePath(pid, id) }

// FindPipes discovers live attach endpoints owned by the current account.
func FindPipes(id int) ([]string, error) { return platform.AttachFindPipes(id) }

// ListenLocal opens the platform attach endpoint.
func ListenLocal(path string) (net.Listener, error) { return platform.AttachListenLocal(path) }

func dialAttach(ctx context.Context, path string) (net.Conn, error) {
	return platform.AttachDial(ctx, path)
}

func enterClientConsole(inputTTY, outputTTY bool) (func() error, error) {
	return platform.AttachEnterClientConsole(inputTTY, outputTTY)
}

func resizeEvents() (<-chan os.Signal, func()) { return platform.AttachResizeEvents() }

func readClientInput(ctx context.Context, file *os.File, buf []byte) (int, error) {
	return platform.AttachReadClientInput(ctx, file, buf)
}

func waitClientInput(done <-chan struct{}) { platform.AttachWaitClientInput(done) }

func isExpectedDisconnect(err error) bool { return platform.AttachIsExpectedDisconnect(err) }
