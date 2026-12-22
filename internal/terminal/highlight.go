package terminal

import (
	"image/color"
	"strings"
	"unicode/utf16"

	"tuios.dev/shot"
)

type Highlight struct {
	Row, StartCol, EndCol int
	Text                  string
}
type Highlights struct {
	Spans   []Highlight
	Omitted int
	Dense   bool
}

// findHighlights compares effective backgrounds only within the viewport.
func findHighlights(rows []readRow, start, history int, theme string) Highlights {
	palette, _, _ := themePalette(theme)
	counts := make(map[color.RGBA]int)
	order := make([]color.RGBA, 0)
	total := 0
	for i, row := range rows {
		if start+i < history {
			continue
		}
		for _, c := range row.cells {
			if c.Width == 0 {
				continue
			}
			bg := shot.MakeCell(c.Content, c.Width, c.Style, c.Link, palette).BG
			if _, ok := counts[bg]; !ok {
				order = append(order, bg)
			}
			counts[bg]++
			total++
		}
	}
	if total == 0 {
		return Highlights{}
	}
	dominant := order[0]
	for _, bg := range order[1:] {
		if counts[bg] > counts[dominant] {
			dominant = bg
		}
	}
	if (total-counts[dominant])*10 > total*4 {
		return Highlights{Dense: true}
	}
	var spans []Highlight
	for i, row := range rows {
		if start+i < history {
			continue
		}
		var active bool
		var bg color.RGBA
		var begin, end int
		var text strings.Builder
		flush := func() {
			if active {
				trimmed := strings.TrimSpace(text.String())
				if trimmed != "" {
					spans = append(spans, Highlight{Row: start + i - history + 1, StartCol: begin, EndCol: end, Text: trimmed})
				}
			}
			active = false
			text.Reset()
		}
		for x, c := range row.cells {
			if c.Width == 0 {
				continue
			}
			current := shot.MakeCell(c.Content, c.Width, c.Style, c.Link, palette).BG
			if current == dominant {
				flush()
				continue
			}
			col := x + 1
			if active && (current != bg || col != end+1) {
				flush()
			}
			if !active {
				active = true
				bg = current
				begin = col
			}
			if c.Content == "" {
				text.WriteByte(' ')
			} else {
				text.WriteString(c.Content)
			}
			end = col
			if c.Width == 2 {
				end++
			}
		}
		flush()
	}
	omitted := max(0, len(spans)-20)
	if len(spans) > 20 {
		spans = spans[:20]
	}
	return Highlights{Spans: spans, Omitted: omitted}
}

// MarkedText returns a copy with the visible cursor marked as in the upstream
// text renderer. Cursor indices in ReadWindow are UTF-16 code units.
func (w ReadWindow) MarkedText(showCursor bool) []string {
	lines := append([]string(nil), w.Text...)
	if showCursor && !w.CursorHidden && w.CursorLine >= 0 && w.CursorLine < len(lines) {
		units := utf16.Encode([]rune(lines[w.CursorLine]))
		index := w.CursorIndex
		if index > len(units) {
			units = append(units, make([]uint16, index-len(units))...)
			for i := len(utf16.Encode([]rune(lines[w.CursorLine]))); i < index; i++ {
				units[i] = ' '
			}
		}
		if index < len(units) && w.CursorLength == 0 {
			units = append(units[:index], units[index+1:]...)
		}
		units = append(units, 0)
		copy(units[index+1:], units[index:])
		units[index] = '▌'
		lines[w.CursorLine] = string(utf16.Decode(units))
	} else if w.CursorLine >= 0 {
		for len(lines) > 0 && lines[len(lines)-1] == "" {
			lines = lines[:len(lines)-1]
		}
	}
	return lines
}
