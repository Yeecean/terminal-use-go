package terminal

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

type mouseState struct{ tracking, sgr, alternate, application bool }

func (t *Terminal) mouseState(col, row int) (mouseState, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if col < 1 || row < 1 || col > t.emu.Width() || row > t.emu.Height() {
		return mouseState{}, fmt.Errorf("mouse coordinates outside terminal")
	}
	modes := t.emu.GetModes()
	return mouseState{t.emu.HasMouseMode(), modes[1006], t.emu.IsAltScreen(), modes[1]}, nil
}

func mouseEvent(button byte, col, row int, sgr, release bool) (string, error) {
	if sgr {
		return ansi.MouseSgr(button, col-1, row-1, release), nil
	}
	if col > 95 || row > 95 {
		return "", errors.New("legacy mouse coordinates cannot exceed 95")
	}
	if release {
		button = 3
	}
	return ansi.MouseX10(button, col-1, row-1), nil
}

// Click with preview true checks coordinates without sending any input.
func (t *Terminal) Click(ctx context.Context, col, row int, preview bool) error {
	state, err := t.mouseState(col, row)
	if err != nil {
		return err
	}
	if preview {
		return nil
	}
	if !state.tracking {
		return errors.New("mouse tracking is not enabled")
	}
	press, err := mouseEvent(0, col, row, state.sgr, false)
	if err != nil {
		return err
	}
	release, err := mouseEvent(0, col, row, state.sgr, true)
	if err != nil {
		return err
	}
	return t.Write(ctx, []byte(press+release))
}

// Scroll sends wheel events to tracking applications, or cursor keys to an
// alternate-screen application. A normal shell rejects the operation.
func (t *Terminal) Scroll(ctx context.Context, direction string, amount, col, row int) (string, error) {
	if direction != "up" && direction != "down" {
		return "", errors.New("scroll direction must be up or down")
	}
	if amount < 1 || amount > 100 {
		return "", errors.New("scroll amount must be 1–100")
	}
	state, err := t.mouseState(col, row)
	if err != nil {
		return "", err
	}
	var seq, via string
	if state.tracking {
		button := byte(64)
		if direction == "down" {
			button = 65
		}
		seq, err = mouseEvent(button, col, row, state.sgr, false)
		via = "wheel"
	} else if state.alternate {
		key := "ArrowUp"
		if direction == "down" {
			key = "ArrowDown"
		}
		seq, err = keySequence(key, state.application)
		via = "arrows"
	} else {
		return "", errors.New("foreground program has not enabled mouse tracking or alternate screen")
	}
	if err != nil {
		return "", err
	}
	return via, t.Write(ctx, []byte(strings.Repeat(seq, amount)))
}
