package mcp

import (
	"context"
	"fmt"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"terminal-use-go/internal/session"
	"terminal-use-go/internal/terminal"
)

type pressArgs struct {
	SessionID int    `json:"sessionId"`
	Key       string `json:"key"`
	Count     *int   `json:"count"`
	IdleMs    *int   `json:"idleMs"`
	MaxWaitMs *int   `json:"maxWaitMs"`
}

func (s *Server) press(ctx context.Context, _ *sdk.CallToolRequest, a pressArgs) (*sdk.CallToolResult, any, error) {
	sess, notice, err := s.prepare(ctx, a.SessionID, false)
	if err != nil || notice != nil {
		return notice, nil, err
	}
	count := ptr(a.Count, 1)
	message := fmt.Sprintf("Pressed %s.", a.Key)
	if count != 1 {
		message = fmt.Sprintf("Pressed %s x %d.", a.Key, count)
	}
	result, err := performInput(ctx, sess, a.IdleMs, a.MaxWaitMs, message, func(t *terminal.Terminal) error { return t.Press(ctx, a.Key, count) })
	return result, nil, err
}

type scrollArgs struct {
	SessionID int    `json:"sessionId"`
	Direction string `json:"direction"`
	Amount    *int   `json:"amount"`
	Col       *int   `json:"col"`
	Row       *int   `json:"row"`
	IdleMs    *int   `json:"idleMs"`
	MaxWaitMs *int   `json:"maxWaitMs"`
}

func (s *Server) scroll(ctx context.Context, _ *sdk.CallToolRequest, a scrollArgs) (*sdk.CallToolResult, any, error) {
	sess, notice, err := s.prepare(ctx, a.SessionID, false)
	if err != nil || notice != nil {
		return notice, nil, err
	}
	var description string
	result, err := performInput(ctx, sess, a.IdleMs, a.MaxWaitMs, "", func(t *terminal.Terminal) error {
		cols, rows := t.Size()
		col, row := ptr(a.Col, (cols+1)/2), ptr(a.Row, (rows+1)/2)
		amount := ptr(a.Amount, 3)
		via, e := t.Scroll(ctx, a.Direction, amount, col, row)
		if e != nil {
			return e
		}
		if via == "wheel" {
			description = fmt.Sprintf("Scrolled %s %d notches at (col %d, row %d).", a.Direction, amount, col, row)
		} else {
			description = fmt.Sprintf("Sent %d arrow keys: the program does not track the mouse, so the wheel acts as arrow keys.", amount)
		}
		return nil
	})
	if err != nil {
		if strings.Contains(err.Error(), "foreground program has not enabled mouse tracking or alternate screen") {
			return nil, nil, fmt.Errorf("Nothing to scroll: the foreground program is not full-screen and has not enabled the mouse, so the wheel would only move the terminal's own scrollback. Read earlier output with terminal_read (`page: 1` is the screen before this one).")
		}
		return nil, nil, err
	}
	if len(result.Content) > 0 {
		if c, ok := result.Content[0].(*sdk.TextContent); ok {
			c.Text = description + c.Text
		}
	}
	return result, nil, nil
}
func performInput(ctx context.Context, sess *session.Session, idle, maxWait *int, message string, action func(*terminal.Terminal) error) (*sdk.CallToolResult, error) {
	var outcome terminal.SettleResult
	var term *terminal.Terminal
	err := sess.Use(ctx, func(t *terminal.Terminal) error {
		term = t
		var e error
		outcome, e = t.Perform(ctx, terminal.SettleOptions{Idle: millis(idle), MaxWait: millis(maxWait)}, func(context.Context) error { return action(t) })
		return e
	})
	if err != nil {
		return nil, err
	}
	note := fmt.Sprintf("Settled in %dms (%d bytes received).", outcome.Elapsed.Milliseconds(), outcome.Received)
	if outcome.TimedOut {
		note = fmt.Sprintf("Buffer was still active after %dms (%d bytes received). Call `terminal_wait` to wait for the command to finish.", outcome.Elapsed.Milliseconds(), outcome.Received)
	}
	if outcome.Exited {
		exit, _ := term.Wait(context.Background())
		if term.IsCommand() {
			note += fmt.Sprintf("\nThe command exited (exit code %d); its final screen stays readable.", exit.ExitCode)
		} else {
			note += fmt.Sprintf("\nThe shell exited (exit code %d); the next call will auto-respawn.", exit.ExitCode)
		}
	}
	win, err := term.Read(0, 0, true)
	if err != nil {
		return nil, err
	}
	return text(message + "\n" + note + "\n\n" + render(win, true, true)), nil
}

type resizeArgs struct {
	SessionID int  `json:"sessionId"`
	Cols      *int `json:"cols"`
	Rows      *int `json:"rows"`
}

func (s *Server) resize(ctx context.Context, _ *sdk.CallToolRequest, a resizeArgs) (*sdk.CallToolResult, any, error) {
	sess, notice, err := s.prepare(ctx, a.SessionID, false)
	if err != nil || notice != nil {
		return notice, nil, err
	}
	term, err := sess.View()
	if err != nil {
		return nil, nil, err
	}
	oldCols, oldRows := term.Size()
	if err = sess.Resize(ctx, ptr(a.Cols, 0), ptr(a.Rows, 0)); err != nil {
		return nil, nil, err
	}
	term, err = sess.View()
	if err != nil {
		return nil, nil, err
	}
	cols, rows := term.Size()
	if cols == oldCols && rows == oldRows {
		return text(fmt.Sprintf("Terminal already %dx%d; no change.\n\n%s", cols, rows, formatState(term.BufferState()))), nil, nil
	}
	return text(fmt.Sprintf("Resized terminal from %dx%d to %dx%d.\n\n%s", oldCols, oldRows, cols, rows, formatState(term.BufferState()))), nil, nil
}

type resetArgs struct {
	SessionID int     `json:"sessionId"`
	HardReset bool    `json:"hardReset"`
	Cols      *int    `json:"cols"`
	Rows      *int    `json:"rows"`
	Shell     *string `json:"shell"`
	Cwd       *string `json:"cwd"`
}

func (s *Server) reset(ctx context.Context, _ *sdk.CallToolRequest, a resetArgs) (*sdk.CallToolResult, any, error) {
	sess, notice, err := s.prepare(ctx, a.SessionID, true)
	if err != nil || notice != nil {
		return notice, nil, err
	}
	if a.HardReset {
		err = sess.HardReset(ctx, session.ResetOverrides{Cols: a.Cols, Rows: a.Rows, Shell: a.Shell, Cwd: a.Cwd})
	} else {
		idle, maxWait := 200, 2000
		err = sess.Use(ctx, func(t *terminal.Terminal) error {
			_, e := t.Perform(ctx, terminal.SettleOptions{Idle: millis(&idle), MaxWait: millis(&maxWait)}, func(c context.Context) error { return t.SoftReset(c) })
			return e
		})
	}
	if err != nil {
		return nil, nil, err
	}
	d, ok := s.descriptor(a.SessionID)
	if !ok {
		return nil, nil, session.ErrUnknown
	}
	if !a.HardReset {
		term, e := sess.View()
		if e != nil {
			return nil, nil, e
		}
		return text(fmt.Sprintf("Soft reset: buffer wiped, shell process (pid %d) preserved.\n\n%s", d.PID, formatState(term.BufferState()))), nil, nil
	}
	if !d.Command {
		term, e := sess.View()
		if e != nil {
			return nil, nil, e
		}
		if e = waitReady(ctx, term); e != nil {
			return nil, nil, e
		}
	}
	what := fmt.Sprintf("spawned a fresh %s", d.Shell)
	if d.Command {
		what = fmt.Sprintf("running `%s` again", ptr(d.CommandText, ""))
	}
	term, e := sess.View()
	if e != nil {
		return nil, nil, e
	}
	return text(fmt.Sprintf("Hard reset: %s (pid %d) at %s, %dx%d.\n\n%s", what, d.PID, d.Cwd, d.Cols, d.Rows, formatState(term.BufferState()))), nil, nil
}
