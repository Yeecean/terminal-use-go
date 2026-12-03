package terminal

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"tuios.dev/vt"
	"tuios.dev/vt/snapshot"
)

func TestReadPagesFromCommand(t *testing.T) {
	cmd := `(for /L %i in (1,1,45) do @echo row-%i) & exit /b 0`
	term, err := Start(Config{Shell: "cmd.exe", Command: &cmd, Cols: 80, Rows: 6})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	result, err := term.Wait(ctx)
	if err != nil || result.Err != nil || result.ExitCode != 0 {
		t.Fatalf("result=%+v error=%v", result, err)
	}
	recent, err := term.Read(5, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	previous, err := term.Read(5, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(recent.Text, "\n"), "row-45") || strings.Contains(strings.Join(previous.Text, "\n"), "row-45") {
		t.Fatalf("recent=%+v previous=%+v", recent, previous)
	}
	if recent.Page != 0 || previous.Page != 1 || previous.End+1 != recent.Start {
		t.Fatalf("page metadata: recent=%+v previous=%+v", recent, previous)
	}
	first, err := term.Read(5, 1000000, false)
	if err != nil || first.Page != first.TotalPages-1 || first.Start != 0 {
		t.Fatalf("clamped=%+v err=%v", first, err)
	}
	if _, err = term.Read(1001, 0, false); err == nil {
		t.Fatal("accepted excessive page size")
	}
	if _, err = term.Read(5, -1, false); err == nil {
		t.Fatal("accepted negative page")
	}
}

func TestReadWrappedAndCursor(t *testing.T) {
	emu := vt.NewEmulator(8, 3)
	_, _ = emu.WriteString("abcdefghij")
	term := &Terminal{emu: emu}
	joined, err := term.Read(3, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	split, err := term.Read(3, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(joined.Text) == 0 || joined.Text[0] != "abcdefghij" || joined.Joined != 1 {
		t.Fatalf("joined=%+v", joined)
	}
	if len(split.Text) < 2 || split.Text[0] != "abcdefgh" || split.Text[1] != "ij" {
		t.Fatalf("split=%+v", split)
	}
	if joined.CursorLine != 0 || joined.CursorIndex != 10 {
		t.Fatalf("cursor=%+v", joined)
	}
}

func TestSnapshotRestoresScreenAndHistory(t *testing.T) {
	emu := vt.NewEmulator(12, 3)
	emu.SetScrollbackMaxLines(100)
	_, _ = emu.WriteString("one\r\ntwo\r\nthree\r\nfour\r\n\x1b[?2004h")
	term := &Terminal{emu: emu}
	state, err := term.Snapshot(100)
	if err != nil {
		t.Fatal(err)
	}
	fresh := vt.NewEmulator(12, 3)
	fresh.SetScrollbackMaxLines(100)
	_, _ = fresh.Write(snapshot.Replay(state))
	if fresh.ScrollbackLen() != emu.ScrollbackLen() {
		t.Fatalf("history: %d != %d", fresh.ScrollbackLen(), emu.ScrollbackLen())
	}
	for y := 0; y < 3; y++ {
		for x := 0; x < 12; x++ {
			a, b := emu.CellAt(x, y), fresh.CellAt(x, y)
			if a.Content != b.Content || a.Width != b.Width {
				t.Fatalf("screen cell %d,%d differs", x, y)
			}
		}
	}
	for y := 0; y < emu.ScrollbackLen(); y++ {
		a, b := emu.ScrollbackLine(y), fresh.ScrollbackLine(y)
		if len(a) != len(b) {
			t.Fatal("history width differs")
		}
		for x := range a {
			if a[x].Content != b[x].Content {
				t.Fatalf("history %d,%d differs", x, y)
			}
		}
	}
	if !emu.GetModes()[2004] || !fresh.GetModes()[2004] || fresh.CursorPosition() != emu.CursorPosition() {
		t.Fatal("cursor or mode differs")
	}
}

func TestReadUnicodeCursorAndAlternateScreen(t *testing.T) {
	emu := vt.NewEmulator(10, 3)
	emu.SetScrollbackMaxLines(100)
	_, _ = emu.WriteString("history-1\r\nhistory-2\r\nhistory-3\r\n\x1b[?1049h\x1b[H中😀a")
	term := &Terminal{emu: emu}
	got, err := term.Read(3, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	if got.Start != 0 || got.TotalPages != 1 || got.CursorLine != 0 || got.CursorIndex != 4 || !strings.HasPrefix(got.Text[0], "中😀a") {
		t.Fatalf("unicode alternate screen=%+v", got)
	}
}
func TestReadCursorOnEmptyCells(t *testing.T) {
	emu := vt.NewEmulator(10, 3)
	_, _ = emu.WriteString("a\x1b[1;6H")
	term := &Terminal{emu: emu}
	got, err := term.Read(3, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	if got.CursorLine != 0 || got.CursorIndex != 5 || got.CursorLength != 0 {
		t.Fatalf("cursor on empty cells=%+v", got)
	}
}
func TestSnapshotCellBudget(t *testing.T) {
	if snapshotTooLarge(120, 30, 5000) {
		t.Fatal("default history exceeds budget")
	}
	if snapshotTooLarge(1000, 1000, 0) {
		t.Fatal("one million cells should be allowed")
	}
	if !snapshotTooLarge(1000, 1000, 1) {
		t.Fatal("excessive snapshot accepted")
	}
	if !snapshotTooLarge(1000, 30, 50000) {
		t.Fatal("large history accepted")
	}
}
func TestReadClearsWrapOnExplicitLineFeed(t *testing.T) {
	for _, screen := range []struct{ name, enter string }{{"main", ""}, {"alternate", "\x1b[?1049h"}} {
		for _, control := range []struct{ name, sequence string }{{"LF", "\n"}, {"VT", "\v"}, {"FF", "\f"}} {
			t.Run(screen.name+"/"+control.name, func(t *testing.T) {
				emu := vt.NewEmulator(8, 4)
				term := &Terminal{emu: emu}
				_, _ = emu.WriteString(screen.enter + "abcdefghijklmnopq")
				initial, err := term.Read(4, 0, true)
				if err != nil {
					t.Fatal(err)
				}
				if len(initial.Text) != 1 || initial.Text[0] != "abcdefghijklmnopq" {
					t.Fatalf("genuine soft wrap=%q", initial.Text)
				}
				_, _ = emu.WriteString("\x1b[1;1HABC\r" + control.sequence + "line\r" + control.sequence)
				redrawn, err := term.Read(4, 0, true)
				if err != nil {
					t.Fatal(err)
				}
				want := []string{"ABCdefgh", "linemnop", "q"}
				if !reflect.DeepEqual(redrawn.Text, want) {
					t.Fatalf("explicit newlines remained joined: got %q want %q", redrawn.Text, want)
				}
			})
		}
	}
}
func TestReadAndScreenshotCaptureBufferState(t *testing.T) {
	emu := vt.NewEmulator(8, 3)
	emu.SetScrollbackMaxLines(10)
	_, _ = emu.WriteString("one\r\ntwo\r\nthree\r\nfour")
	term := &Terminal{emu: emu}
	win, err := term.Read(3, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	if win.State.Cols != 8 || win.State.Rows != 3 || win.State.BufferLength != 4 || win.State.ViewportStart != 1 || win.State.ViewportEnd != 3 || win.State.CursorRow != 3 || win.State.CursorCol != 4 || win.State.Alt {
		t.Fatalf("main buffer state: %+v", win.State)
	}
	img, err := term.ScreenshotPNG(0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if img.State != win.State {
		t.Fatalf("screenshot state=%+v read state=%+v", img.State, win.State)
	}
	_, _ = emu.WriteString("\x1b[?1049h\x1b[?25l")
	win, err = term.Read(3, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	if !win.State.Alt || !win.State.CursorHidden || win.State.BufferLength != 3 || win.State.ViewportStart != 0 {
		t.Fatalf("alternate buffer state: %+v", win.State)
	}
}
