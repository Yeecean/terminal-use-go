package terminal

import (
	"fmt"
	"strings"
	"unicode/utf16"

	uv "github.com/charmbracelet/ultraviolet"
	"tuios.dev/vt/snapshot"
)

// ReadWindow describes a page counted backwards from the bottom of the buffer.
// CursorIndex and CursorLength use UTF-16 code units, as in the upstream API.
type BufferState struct {
	Cols, Rows, CursorRow, CursorCol, BufferLength, ViewportStart, ViewportEnd int
	CursorHidden, Alt                                                          bool
}

func (t *Terminal) bufferStateLocked() BufferState {
	cols, rows := t.emu.Width(), t.emu.Height()
	alt := t.emu.IsAltScreen()
	history := t.emu.ScrollbackLen()
	if alt {
		history = 0
	}
	pos := t.emu.CursorPosition()
	return BufferState{Cols: cols, Rows: rows, CursorRow: history + pos.Y, CursorCol: pos.X, BufferLength: history + rows, ViewportStart: history, ViewportEnd: history + rows - 1, CursorHidden: t.emu.IsCursorHidden(), Alt: alt}
}

// BufferState captures the current viewport metadata under the VT lock.
func (t *Terminal) BufferState() BufferState {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.bufferStateLocked()
}

type ReadWindow struct {
	Text                                  []string
	Start, End, Rows, Page, TotalPages    int
	CursorLine, CursorIndex, CursorLength int
	Joined                                int
	CursorHidden                          bool
	Highlights                            Highlights
	State                                 BufferState
}

type readRow struct {
	cells   uv.Line
	wrapped bool
}

func (t *Terminal) Read(rows, page int, joinWrapped bool) (ReadWindow, error) {
	return t.readWindow(rows, page, joinWrapped, true)
}

func (t *Terminal) readWindow(rows, page int, joinWrapped, highlights bool) (ReadWindow, error) {
	t.mu.Lock()
	state := t.bufferStateLocked()
	height, width := state.Rows, state.Cols
	if rows == 0 {
		rows = height
	}
	if rows < 1 || rows > 1000 || page < 0 {
		t.mu.Unlock()
		return ReadWindow{}, fmt.Errorf("rows must be 1–1000 and page nonnegative")
	}
	history := t.emu.ScrollbackLen()
	if t.emu.IsAltScreen() {
		history = 0
	}
	total := history + height
	pages := (total + rows - 1) / rows
	if pages < 1 {
		pages = 1
	}
	if page >= pages {
		page = pages - 1
	}
	end := total - 1 - page*rows
	start := max(0, end-rows+1)
	cursor := t.emu.CursorPosition()
	cursorHidden := t.emu.IsCursorHidden()
	cursorRow := history + cursor.Y
	copied := make([]readRow, 0, end-start+1)
	for y := start; y <= end; y++ {
		line := make(uv.Line, width)
		var wrap bool
		if y < history {
			copy(line, t.emu.ScrollbackLine(y))
			wrap, _ = t.emu.ScrollbackSoftWrapped(y)
		} else {
			for x := 0; x < width; x++ {
				if c := t.emu.CellAt(x, y-history); c != nil {
					line[x] = *c
				}
			}
			wrap, _ = t.emu.RowSoftWrapped(y - history)
		}
		copied = append(copied, readRow{line, wrap})
	}
	t.mu.Unlock()
	out := ReadWindow{Start: start, End: end, Rows: rows, Page: page, TotalPages: pages, CursorLine: -1, CursorHidden: cursorHidden, State: state}
	for i := 0; i < len(copied); i++ {
		var line strings.Builder
		for {
			row := copied[i]
			continues := joinWrapped && row.wrapped && i < len(copied)-1
			col := cursor.X
			if start+i == cursorRow {
				for col > 0 && row.cells[col].Width == 0 {
					col--
				}
				out.CursorLine = len(out.Text)
			}
			for x, c := range row.cells {
				if start+i == cursorRow && x == col {
					out.CursorIndex = utf16Length(line.String())
					if strings.TrimSpace(c.Content) != "" {
						out.CursorLength = utf16Length(c.Content)
					}
				}
				if c.Width == 0 {
					continue
				}
				if c.Content == "" {
					line.WriteByte(' ')
				} else {
					line.WriteString(c.Content)
				}
			}
			if !continues {
				break
			}
			out.Joined++
			i++
		}
		out.Text = append(out.Text, strings.TrimRight(line.String(), " "))
	}
	for len(out.Text) > 0 && out.Text[len(out.Text)-1] == "" && len(out.Text)-1 != out.CursorLine {
		out.Text = out.Text[:len(out.Text)-1]
	}
	if highlights {
		out.Highlights = findHighlights(copied, start, history, t.theme)
	}
	return out, nil
}

func utf16Length(s string) int { return len(utf16.Encode([]rune(s))) }

// Snapshot captures a copy of the screen and up to history newest rows.
func (t *Terminal) Snapshot(history int) (*snapshot.State, error) {
	if history < 0 || history > 50000 {
		return nil, fmt.Errorf("snapshot history must be 0–50000")
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if snapshotTooLarge(t.emu.Width(), t.emu.Height(), min(history, t.emu.ScrollbackLen())) {
		return nil, fmt.Errorf("snapshot exceeds 1000000 cells")
	}
	if history == 0 {
		history = -1
	}
	return snapshot.Capture(t.emu, t.emu.Width(), t.emu.Height(), history, 0), nil
}

// Limit the combined screen and history copied into one snapshot.
func snapshotTooLarge(width, height, history int) bool { return width*(height+history) > 1000000 }
