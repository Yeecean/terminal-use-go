package terminal

import (
	"context"
	"errors"

	"tuios.dev/vt"
)

// SoftReset clears the screen, history and tracked modes while preserving the
// process, then sends Enter so an interactive shell can redraw its prompt.
func (t *Terminal) SoftReset(ctx context.Context) error {
	if ctx == nil {
		return errors.New("context is required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-t.done:
		return ErrClosed
	default:
	}
	t.mu.Lock()
	old := t.emu
	fresh := vt.NewEmulator(old.Width(), old.Height())
	fresh.SetScrollbackMaxLines(t.scrollback)
	t.emu = fresh
	err := old.Close()
	t.mu.Unlock()
	if err != nil {
		return err
	}
	return t.Write(ctx, []byte("\r"))
}
