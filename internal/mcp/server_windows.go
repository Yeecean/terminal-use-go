package mcp

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode/utf16"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"terminal-use-go/internal/attach"
	"terminal-use-go/internal/session"
	"terminal-use-go/internal/terminal"
)

const Version = "0.2.1-go.1"

// The tool contracts come from terminal-use v0.2.1 (MIT, Computer Agent Labs).
//go:embed tools.json
var toolJSON []byte

type Server struct {
	MCP      *sdk.Server
	sessions *session.Manager
	attach   *attach.Hub
	defaults terminal.Config
	tools    map[string]*sdk.Tool
}

func New(manager *session.Manager, defaults terminal.Config, hub *attach.Hub) (*Server, error) {
	if manager == nil || hub == nil {
		return nil, errors.New("session manager and attach hub are required")
	}
	var tools []*sdk.Tool
	if err := json.Unmarshal(toolJSON, &tools); err != nil {
		return nil, err
	}
	s := &Server{MCP: sdk.NewServer(&sdk.Implementation{Name: "terminal-use", Version: Version}, nil), sessions: manager, attach: hub, defaults: defaults, tools: make(map[string]*sdk.Tool)}
	for _, tool := range tools {
		s.tools[tool.Name] = tool
	}
	register(s, s.tools["terminal_create"], s.create)
	register(s, s.tools["terminal_list"], s.list)
	register(s, s.tools["terminal_type"], s.typeText)
	register(s, s.tools["terminal_read"], s.read)
	register(s, s.tools["terminal_destroy"], s.destroy)
	register(s, s.tools["terminal_press"], s.press)
	register(s, s.tools["terminal_scroll"], s.scroll)
	register(s, s.tools["terminal_resize"], s.resize)
	register(s, s.tools["terminal_reset"], s.reset)
	register(s, s.tools["terminal_wait"], s.wait)
	register(s, s.tools["terminal_screenshot"], s.screenshot)
	register(s, s.tools["terminal_click"], s.click)
	register(s, s.tools["terminal_batch"], s.batch)
	return s, nil
}

func register[In any](s *Server, tool *sdk.Tool, handler sdk.ToolHandlerFor[In, any]) {
	sdk.AddTool(s.MCP, tool, func(ctx context.Context, req *sdk.CallToolRequest, args In) (*sdk.CallToolResult, any, error) {
		result, out, err := handler(ctx, req, args)
		if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return result, out, err
		}
		if errors.Is(err, session.ErrUnknown) {
			var id struct {
				SessionID int `json:"sessionId"`
			}
			_ = json.Unmarshal(req.Params.Arguments, &id)
			message := fmt.Sprintf("Unknown sessionId %d.", id.SessionID)
			if tool.Name != "terminal_destroy" {
				message += " Call terminal_create first, or check terminal_list for currently-known ids."
			}
			err = errors.New(message)
		}
		return nil, nil, fmt.Errorf("Error in %s: %w", tool.Name, err)
	})
}

func text(s string) *sdk.CallToolResult {
	return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: s}}}
}
func ptr[T any](value *T, fallback T) T {
	if value != nil {
		return *value
	}
	return fallback
}
func millis(n *int) *time.Duration {
	if n == nil {
		return nil
	}
	v := min(*n, 10001)
	d := time.Duration(v) * time.Millisecond
	return &d
}
func label(id int, name string) string {
	if name != "" {
		return fmt.Sprintf("%d (%q)", id, name)
	}
	return fmt.Sprint(id)
}
func describe(d session.Descriptor) string {
	what := fmt.Sprintf("pid=%d shell=%s", d.PID, d.Shell)
	if d.Command {
		if d.Exited && d.Result != nil {
			what = fmt.Sprintf("EXITED (exit code %d) command=%q", d.Result.ExitCode, ptr(d.CommandText, ""))
		} else {
			what = fmt.Sprintf("pid=%d command=%q", d.PID, ptr(d.CommandText, ""))
		}
	}
	return fmt.Sprintf("[%s] %dx%d %s cwd=%s theme=%s idle=%ds", label(d.ID, d.Label), d.Cols, d.Rows, what, d.Cwd, d.Theme, max(0, int(time.Since(d.LastActivity).Seconds()+0.5)))
}
func (s *Server) descriptor(id int) (session.Descriptor, bool) {
	for _, d := range s.sessions.List() {
		if d.ID == id {
			return d, true
		}
	}
	return session.Descriptor{}, false
}

type createArgs struct {
	Label      *string           `json:"label"`
	Cols       *int              `json:"cols"`
	Rows       *int              `json:"rows"`
	Shell      *string           `json:"shell"`
	Cwd        *string           `json:"cwd"`
	Command    *string           `json:"command"`
	Login      *bool             `json:"login"`
	Env        map[string]string `json:"env"`
	Scrollback *int              `json:"scrollback"`
	Theme      *string           `json:"theme"`
}

func (s *Server) create(ctx context.Context, _ *sdk.CallToolRequest, a createArgs) (*sdk.CallToolResult, any, error) {
	cfg := s.defaults
	cfg.Cols = ptr(a.Cols, cfg.Cols)
	cfg.Rows = ptr(a.Rows, cfg.Rows)
	cfg.Shell = ptr(a.Shell, cfg.Shell)
	cfg.Cwd = ptr(a.Cwd, cfg.Cwd)
	cfg.Command = a.Command
	cfg.Login = ptr(a.Login, cfg.Login)
	cfg.Env = a.Env
	cfg.Scrollback = ptr(a.Scrollback, cfg.Scrollback)
	cfg.Theme = ptr(a.Theme, cfg.Theme)
	sess, err := s.sessions.Create(ctx, cfg, ptr(a.Label, ""))
	if err != nil {
		if sess != nil {
			_ = s.sessions.Destroy(sess.ID())
		}
		return nil, nil, err
	}
	path, err := s.attach.Start(sess.ID())
	if err != nil {
		_ = s.sessions.Destroy(sess.ID())
		return nil, nil, fmt.Errorf("start attach listener: %w", err)
	}
	if cfg.Command == nil {
		term, e := sess.View()
		if e == nil {
			e = waitReady(ctx, term)
		}
		if e != nil {
			_ = s.sessions.Destroy(sess.ID())
			s.attach.Remove(sess.ID())
			return nil, nil, e
		}
	}
	d, ok := s.descriptor(sess.ID())
	if !ok {
		return text(fmt.Sprintf("Created session %d. The shell exited during startup; the next call will restart it.", sess.ID())), nil, nil
	}
	exe, err := os.Executable()
	if err != nil {
		exe = "terminal-use.exe"
	}
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "''") + "'" }
	notice := fmt.Sprintf("FOR THE HUMAN USER (not for you, the agent): if the user wants to look in on this session or type into it from their own terminal alongside you, share this command for them to run in PowerShell:\n    & %s attach %d --socket %s\n(They press Ctrl+] to detach. They can pass --resize to make their terminal size override the session's. The socket survives shell exits and auto-respawns. Do NOT run this command yourself — you already drive this session through the terminal_* tools; the attach command is a separate CLI for the human user.)", quote(exe), d.ID, quote(path))
	return text(fmt.Sprintf("Created session %s.\n%s\n\n%s", label(d.ID, d.Label), describe(d), notice)), nil, nil
}
func waitReady(ctx context.Context, t *terminal.Terminal) error {
	readyCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	idle, cap := 200*time.Millisecond, 3*time.Second
	for {
		_, err := t.Perform(readyCtx, terminal.SettleOptions{Idle: &idle, MaxWait: &cap}, func(context.Context) error { return nil })
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
				return nil
			}
			return err
		}
		select {
		case <-t.Done():
			return nil
		default:
		}
		for _, line := range t.Screen() {
			if strings.TrimSpace(line) != "" {
				return nil
			}
		}
	}
}

type noArgs struct{}

func (s *Server) list(_ context.Context, _ *sdk.CallToolRequest, _ noArgs) (*sdk.CallToolResult, any, error) {
	list, tombs := s.sessions.List(), s.sessions.Tombstones()
	if len(list) == 0 && len(tombs) == 0 {
		return text("No sessions. Call terminal_create to spawn one."), nil, nil
	}
	var b strings.Builder
	if len(list) > 0 {
		fmt.Fprintf(&b, "%d live session(s):\n", len(list))
		for _, d := range list {
			fmt.Fprintln(&b, describe(d))
		}
	} else {
		b.WriteString("0 live sessions.\n")
	}
	if len(tombs) > 0 {
		fmt.Fprintf(&b, "\n%d tombstoned id(s) (call against them to respawn):\n", len(tombs))
		for _, t := range tombs {
			exit := ""
			if t.Reason == "shell-exit" && t.Exit != nil {
				exit = fmt.Sprintf(" (exit code %d)", t.Exit.ExitCode)
			}
			at, expiry := t.At.UTC().Format("2006-01-02T15:04:05.000Z"), t.ExpiresAt.UTC().Format("2006-01-02T15:04:05.000Z")
			fmt.Fprintf(&b, "[%s] tombstoned: %s%s at %s, expires %s\n", label(t.ID, t.Label), t.Reason, exit, at, expiry)
		}
	}
	return text(strings.TrimRight(b.String(), "\n")), nil, nil
}

type idArgs struct {
	SessionID int `json:"sessionId"`
}

func (s *Server) destroy(_ context.Context, _ *sdk.CallToolRequest, a idArgs) (*sdk.CallToolResult, any, error) {
	d, live := s.descriptor(a.SessionID)
	name := ""
	pid := 0
	if live {
		name = d.Label
		pid = d.PID
	} else {
		for _, t := range s.sessions.Tombstones() {
			if t.ID == a.SessionID {
				name = t.Label
				break
			}
		}
	}
	if err := s.sessions.Destroy(a.SessionID); err != nil {
		return nil, nil, err
	}
	s.attach.Remove(a.SessionID)
	suffix := " (was already tombstoned)."
	if pid > 0 {
		suffix = fmt.Sprintf(" (was pid %d).", pid)
	}
	return text(fmt.Sprintf("Destroyed session %s%s", label(a.SessionID, name), suffix)), nil, nil
}

func (s *Server) prepare(ctx context.Context, id int, allowExited bool) (*session.Session, *sdk.CallToolResult, error) {
	sess, tomb, err := s.sessions.Prepare(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	if tomb == nil {
		if !allowExited {
			if d, ok := s.descriptor(id); ok && d.Command && d.Exited && d.Result != nil {
				result := text(fmt.Sprintf("Session %s ran `%s`, which exited (exit code %d). There is no process left to send input to. Its final screen is still readable with terminal_read / terminal_screenshot; terminal_reset with hardReset: true runs the command again; terminal_destroy removes the session.", label(id, d.Label), ptr(d.CommandText, ""), d.Result.ExitCode))
				result.IsError = true
				return sess, result, nil
			}
		}
		return sess, nil, nil
	}
	term, err := sess.View()
	if err == nil {
		err = waitReady(ctx, term)
	}
	if err != nil {
		return nil, nil, err
	}
	head := fmt.Sprintf("Session %s", label(id, tomb.Label))
	at := tomb.At.UTC().Format("2006-01-02T15:04:05.000Z")
	tail := "A fresh shell has been spawned (reusing the same sessionId) and is ready for new commands — re-issue your command if it's still relevant."
	var msg string
	switch tomb.Reason {
	case "shell-exit":
		code := -1
		if tomb.Exit != nil {
			code = tomb.Exit.ExitCode
		}
		msg = fmt.Sprintf("%s's shell exited (exit code %d) at %s between calls. %s", head, code, at, tail)
	case "idle-killed":
		msg = fmt.Sprintf("%s was terminated due to inactivity at %s. %s", head, at, tail)
	default:
		msg = fmt.Sprintf("%s was evicted at %s because the session cap was reached and this was the least-recently-used session. %s", head, at, tail)
	}
	if len(tomb.FinalScreen) > 0 {
		msg += "\n\nLast screen before the shell exited:\n---\n" + strings.Join(tomb.FinalScreen, "\n") + "\n---"
	}
	result := text(msg)
	result.IsError = true
	return sess, result, nil
}

type typeArgs struct {
	SessionID int    `json:"sessionId"`
	Text      string `json:"text"`
	Paste     bool   `json:"paste"`
	IdleMs    *int   `json:"idleMs"`
	MaxWaitMs *int   `json:"maxWaitMs"`
}

func (s *Server) typeText(ctx context.Context, _ *sdk.CallToolRequest, a typeArgs) (*sdk.CallToolResult, any, error) {
	sess, notice, err := s.prepare(ctx, a.SessionID, false)
	if err != nil || notice != nil {
		return notice, nil, err
	}
	var outcome terminal.SettleResult
	var bracketed bool
	var term *terminal.Terminal
	err = sess.Use(ctx, func(t *terminal.Terminal) error {
		term = t
		var e error
		outcome, e = t.Perform(ctx, terminal.SettleOptions{Idle: millis(a.IdleMs), MaxWait: millis(a.MaxWaitMs)}, func(c context.Context) error {
			if a.Paste {
				var x error
				bracketed, x = t.Paste(c, a.Text)
				return x
			}
			return t.TypeText(c, a.Text)
		})
		return e
	})
	if err != nil {
		return nil, nil, err
	}
	count := len(utf16.Encode([]rune(a.Text)))
	var b strings.Builder
	if a.Paste {
		mode := "plain input (the program has not enabled bracketed paste, so each newline acted as Enter)"
		if bracketed {
			mode = "a bracketed paste"
		}
		fmt.Fprintf(&b, "Pasted %d chars as %s.\n", count, mode)
	} else {
		fmt.Fprintf(&b, "Typed %d chars.\n", count)
	}
	if outcome.TimedOut {
		fmt.Fprintf(&b, "Buffer was still active after %dms (%d bytes received). Call `terminal_wait` to wait for the command to finish.\n", outcome.Elapsed.Milliseconds(), outcome.Received)
	} else {
		fmt.Fprintf(&b, "Settled in %dms (%d bytes received).\n", outcome.Elapsed.Milliseconds(), outcome.Received)
	}
	if outcome.Exited {
		result, _ := term.Wait(context.Background())
		if term.IsCommand() {
			fmt.Fprintf(&b, "\nThe command exited (exit code %d). Its final screen stays readable; terminal_reset with hardReset: true runs it again.\n", result.ExitCode)
		} else {
			fmt.Fprintf(&b, "\nThe shell exited during this call (exit code %d). The next tool call will auto-respawn — re-issue your command if relevant.\n", result.ExitCode)
		}
	}
	win, e := term.Read(0, 0, true)
	if e != nil {
		return nil, nil, e
	}
	b.WriteString("\n" + render(win, true, true))
	return text(b.String()), nil, nil
}

type readArgs struct {
	SessionID   int   `json:"sessionId"`
	Rows        *int  `json:"rows"`
	Page        *int  `json:"page"`
	JoinWrapped *bool `json:"joinWrapped"`
	Highlights  *bool `json:"highlights"`
	Cursor      *bool `json:"cursor"`
}

func (s *Server) read(ctx context.Context, _ *sdk.CallToolRequest, a readArgs) (*sdk.CallToolResult, any, error) {
	sess, notice, err := s.prepare(ctx, a.SessionID, true)
	if err != nil || notice != nil {
		return notice, nil, err
	}
	term, err := sess.View()
	if err != nil {
		return nil, nil, err
	}
	win, err := term.Read(ptr(a.Rows, 0), ptr(a.Page, 0), ptr(a.JoinWrapped, true))
	if err != nil {
		return nil, nil, err
	}
	prefix := ""
	if d, ok := s.descriptor(a.SessionID); ok && d.Command && d.Exited && d.Result != nil {
		prefix = fmt.Sprintf("The command exited (exit code %d); this is its final screen.\n", d.Result.ExitCode)
	}
	return text(prefix + render(win, ptr(a.Cursor, true), ptr(a.Highlights, true))), nil, nil
}
func formatState(state terminal.BufferState) string {
	alt, hidden := "", ""
	if state.Alt {
		alt = " (alt buffer active)"
	}
	if state.CursorHidden {
		hidden = " (hidden)"
	}
	return fmt.Sprintf("Terminal: %dx%d%s, cursor at row=%d col=%d%s, buffer length %d, viewport rows %d..%d.", state.Cols, state.Rows, alt, state.CursorRow, state.CursorCol, hidden, state.BufferLength, state.ViewportStart, state.ViewportEnd)
}
func render(w terminal.ReadWindow, cursor, highlights bool) string {
	var b strings.Builder
	b.WriteString(formatState(w.State) + "\n\n")
	lines := w.MarkedText(cursor)
	if len(lines) == 0 {
		b.WriteString("(empty buffer)")
		return b.String()
	}
	notes := []string{fmt.Sprintf("%d rows per page", w.Rows)}
	if w.Joined > 0 {
		suffix := "s"
		if w.Joined == 1 {
			suffix = ""
		}
		notes = append(notes, fmt.Sprintf("%d soft-wrapped row%s joined to the line above", w.Joined, suffix))
	}
	if cursor && !w.CursorHidden && w.CursorLine >= 0 && w.CursorLine < len(w.Text) {
		note := "cursor marked with \"▌\""
		units := utf16.Encode([]rune(w.Text[w.CursorLine]))
		if w.CursorLength > 0 && w.CursorIndex < len(units) {
			end := min(len(units), w.CursorIndex+w.CursorLength)
			char := string(utf16.Decode(units[w.CursorIndex:end]))
			note += fmt.Sprintf(", inserted in front of the %q it is on", char)
		}
		notes = append(notes, note)
	}
	fmt.Fprintf(&b, "Showing rows %d..%d (page %d of %d, %s):\n---\n%s\n---", w.Start, w.End, w.Page+1, w.TotalPages, strings.Join(notes, "; "), strings.Join(lines, "\n"))
	if highlights {
		if w.Highlights.Dense {
			b.WriteString("\nMuch of this screen is drawn on colored backgrounds, so highlights are not listed — use terminal_screenshot to see what is selected.")
		} else if len(w.Highlights.Spans) > 0 {
			b.WriteString("\nHighlighted on screen (reverse video or background color; screen row, columns):")
			for _, span := range w.Highlights.Spans {
				fmt.Fprintf(&b, "\n  row %d, cols %d-%d: %q", span.Row, span.StartCol, span.EndCol, span.Text)
			}
			if w.Highlights.Omitted > 0 {
				fmt.Fprintf(&b, "\n  …and %d more.", w.Highlights.Omitted)
			}
		}
	}
	return b.String()
}
