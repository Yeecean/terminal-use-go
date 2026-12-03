package terminal

import (
	"fmt"
	"strings"
	"testing"

	"tuios.dev/vt"
)

func TestReadHighlightsAndCursorMarker(t *testing.T) {
	emu := vt.NewEmulator(20, 5)
	_, _ = emu.WriteString("plain\x1b[2;3H\x1b[7m中A\x1b[0m\x1b[1;6H")
	term := &Terminal{emu: emu}
	window, err := term.Read(5, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(window.Highlights.Spans) != 1 {
		t.Fatalf("highlights=%+v", window.Highlights)
	}
	span := window.Highlights.Spans[0]
	if span.Row != 2 || span.StartCol != 3 || span.EndCol != 5 || span.Text != "中A" {
		t.Fatalf("span=%+v", span)
	}
	marked := window.MarkedText(true)
	if marked[0] != "plain▌" {
		t.Fatalf("marked=%q cursor=%+v", marked, window)
	}
	if strings.Contains(window.Text[0], "▌") {
		t.Fatal("marking modified source text")
	}
	_, _ = emu.WriteString("\x1b[?25l")
	hidden, err := term.Read(5, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	if !hidden.CursorHidden || strings.Contains(strings.Join(hidden.MarkedText(true), "\n"), "▌") {
		t.Fatalf("hidden cursor=%+v", hidden)
	}
}

func TestReadHighlightsDenseAndCap(t *testing.T) {
	dense := vt.NewEmulator(10, 3)
	_, _ = dense.WriteString("\x1b[41m" + strings.Repeat("X", 14))
	term := &Terminal{emu: dense}
	w, err := term.Read(3, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	if !w.Highlights.Dense || len(w.Highlights.Spans) != 0 {
		t.Fatalf("dense highlights=%+v", w.Highlights)
	}
	sparse := vt.NewEmulator(10, 30)
	for row := 1; row <= 30; row++ {
		_, _ = fmt.Fprintf(sparse, "\x1b[%d;1H\x1b[41mX\x1b[0m", row)
	}
	term = &Terminal{emu: sparse}
	w, err = term.Read(30, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	if w.Highlights.Dense || len(w.Highlights.Spans) != 20 || w.Highlights.Omitted != 10 {
		t.Fatalf("capped highlights=%+v", w.Highlights)
	}
}

func TestMarkedTextUnicodeCursor(t *testing.T) {
	emu := vt.NewEmulator(12, 3)
	_, _ = emu.WriteString("中😀a\x1b[1;5H")
	term := &Terminal{emu: emu}
	w, err := term.Read(3, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	lines := w.MarkedText(true)
	if lines[0] != "中😀▌a" {
		t.Fatalf("marked unicode=%q window=%+v", lines, w)
	}
}
func TestHistoryPageHasNoViewportHighlights(t *testing.T) {
	emu := vt.NewEmulator(10, 3)
	emu.SetScrollbackMaxLines(100)
	_, _ = emu.WriteString("\x1b[41mold-one\x1b[0m\r\nold-two\r\nold-three\r\nnew-one\r\nnew-two\r\nnew-three")
	term := &Terminal{emu: emu}
	w, err := term.Read(3, 1, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(w.Highlights.Spans) != 0 || w.Highlights.Dense {
		t.Fatalf("historical highlights=%+v", w.Highlights)
	}
}
func TestReadHighlightsRespectThemeBackground(t *testing.T) {
	emu := vt.NewEmulator(20, 3)
	_, _ = emu.WriteString("\x1b[48;2;30;30;30mselected\x1b[0m")
	term := &Terminal{emu: emu, theme: "light"}
	light, err := term.Read(3, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(light.Highlights.Spans) != 1 || light.Highlights.Spans[0].Text != "selected" {
		t.Fatalf("light highlights=%+v", light.Highlights)
	}
	term.theme = "dark"
	dark, err := term.Read(3, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(dark.Highlights.Spans) != 0 {
		t.Fatalf("dark highlights=%+v", dark.Highlights)
	}
}
