package terminal

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"os"
	"strings"
	"testing"
	"time"

	"tuios.dev/shot"
	"tuios.dev/vt"
)

func TestScreenshotRealCJKAndColor(t *testing.T) {
	cmd := `Write-Host ('COLOR-' + 42) -ForegroundColor Red; Write-Output ('中' + '文')`
	term, err := Start(Config{Command: &cmd, Cols: 80, Rows: 12})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	result, err := term.Wait(ctx)
	if err != nil || result.Err != nil || result.ExitCode != 0 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	grid, _, _, err := term.screenshotGrid(0, nil)
	if err != nil {
		t.Fatal(err)
	}
	var rendered strings.Builder
	red := false
	for _, row := range grid.Cells {
		for _, cell := range row {
			rendered.WriteString(cell.Cluster)
			if cell.Cluster == "C" && cell.FG.R > 150 && cell.FG.G < 100 {
				red = true
			}
		}
		rendered.WriteByte('\n')
	}
	if !strings.Contains(rendered.String(), "中文") || !strings.Contains(rendered.String(), "COLOR-42") || !red {
		t.Fatalf("grid missing Chinese or red text: %q", rendered.String())
	}
	screenshot, err := term.ScreenshotPNG(0, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range screenshot.MissingGlyphs {
		if r == '中' || r == '文' {
			t.Fatalf("CJK glyph missing: %q", screenshot.MissingGlyphs)
		}
	}
	decoded, err := png.Decode(bytes.NewReader(screenshot.PNG))
	if err != nil || decoded.Bounds().Dx() == 0 || decoded.Bounds().Dy() == 0 {
		t.Fatalf("PNG decode=%v err=%v", decoded, err)
	}
	foundRed := false
	b := decoded.Bounds()
	for y := b.Min.Y; y < b.Max.Y && !foundRed; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, b, _ := decoded.At(x, y).RGBA()
			if r > 40000 && g < 25000 && b < 25000 {
				foundRed = true
				break
			}
		}
	}
	if !foundRed {
		t.Fatal("decoded PNG has no red pixels")
	}
	preview, err := term.ScreenshotPNG(0, &Point{Col: 10, Row: 5})
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(preview.PNG))
	if err != nil {
		t.Fatal(err)
	}
	foundMarker := false
	b = img.Bounds()
	for y := b.Min.Y; y < b.Max.Y && !foundMarker; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			if r == 0xffff && g == 0 && b == 0xffff {
				foundMarker = true
				break
			}
		}
	}
	if !foundMarker {
		t.Fatal("preview marker not present")
	}
}

func TestScreenshotPagesAndThemes(t *testing.T) {
	emu := vt.NewEmulator(8, 3)
	emu.SetScrollbackMaxLines(100)
	_, _ = emu.WriteString("old-1\r\nold-2\r\nold-3\r\nnew-1\r\nnew-2")
	term := &Terminal{emu: emu}
	recent, _, _, err := term.screenshotGrid(0, nil)
	if err != nil {
		t.Fatal(err)
	}
	old, p, _, err := term.screenshotGrid(1000, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p == 0 || bytes.Equal(shot.RenderText(recent), shot.RenderText(old)) {
		t.Fatalf("page=%d recent=%q old=%q", p, shot.RenderText(recent), shot.RenderText(old))
	}
	for _, tc := range []struct{ name, bg string }{{"dark", "#1e1e1e"}, {"light", "#ffffff"}, {"solarized-dark", "#002b36"}, {"solarized-light", "#fdf6e3"}} {
		p, _, err := themePalette(tc.name)
		if err != nil || shot.Hex(p.BG) != tc.bg {
			t.Errorf("theme %s bg=%s err=%v", tc.name, shot.Hex(p.BG), err)
		}
	}
	if _, _, err := themePalette("invalid"); err == nil {
		t.Fatal("accepted invalid theme")
	}
	if _, _, _, err := term.screenshotGrid(-1, nil); err == nil {
		t.Fatal("accepted negative page")
	}
	if _, _, _, err := term.screenshotGrid(0, &Point{Col: 9, Row: 1}); err == nil {
		t.Fatal("accepted invalid preview")
	}
}

func TestScreenshotHistoryDoesNotDrawOutOfWindowCursor(t *testing.T) {
	emu := vt.NewEmulator(8, 3)
	emu.SetScrollbackMaxLines(100)
	_, _ = emu.WriteString("one\r\ntwo\r\nthree\r\nfour\r\nfive\x1b[1;3H")
	term := &Terminal{emu: emu}
	if _, _, _, err := term.screenshotGrid(1, nil); err != nil {
		t.Fatal(err)
	}
}

// The fixture is exported from the locked upstream v0.2.1 palette module.
func TestScreenshotAllUpstreamThemeColors(t *testing.T) {
	data, err := os.ReadFile("../../tests/testdata/upstream/v0.2.1/themes.json")
	if err != nil {
		t.Fatal(err)
	}
	var themes map[string]struct {
		Background, Foreground, Cursor string
		ANSI                           []string
	}
	if err = json.Unmarshal(data, &themes); err != nil {
		t.Fatal(err)
	}
	if len(themes) != 4 {
		t.Fatalf("fixture has %d themes", len(themes))
	}
	for name, want := range themes {
		t.Run(name, func(t *testing.T) {
			if len(want.ANSI) != 16 {
				t.Fatalf("fixture has %d ANSI colors", len(want.ANSI))
			}
			emu := vt.NewEmulator(16, 16)
			_, _ = emu.WriteString("\x1b[?25l")
			for i := 0; i < 256; i++ {
				_, _ = fmt.Fprintf(emu, "\x1b[%d;%dH\x1b[38;5;%d;48;5;%dmX", i/16+1, i%16+1, i, i)
			}
			term := &Terminal{emu: emu, theme: name}
			grid, _, _, err := term.screenshotGrid(0, nil)
			if err != nil {
				t.Fatal(err)
			}
			palette, cursor, err := themePalette(name)
			if err != nil {
				t.Fatal(err)
			}
			if shot.Hex(grid.BG) != want.Background || shot.Hex(grid.FG) != want.Foreground || shot.Hex(cursor) != want.Cursor {
				t.Fatalf("defaults bg=%s fg=%s cursor=%s", shot.Hex(grid.BG), shot.Hex(grid.FG), shot.Hex(cursor))
			}
			if shot.Hex(palette.BG) != want.Background {
				t.Fatal("palette background mismatch")
			}
			levels := []int{0, 95, 135, 175, 215, 255}
			for i := 0; i < 256; i++ {
				expected := ""
				switch {
				case i < 16:
					expected = want.ANSI[i]
				case i < 232:
					n := i - 16
					expected = fmt.Sprintf("#%02x%02x%02x", levels[n/36], levels[(n/6)%6], levels[n%6])
				default:
					v := 8 + (i-232)*10
					expected = fmt.Sprintf("#%02x%02x%02x", v, v, v)
				}
				cell := grid.Cells[i/16][i%16]
				if cell.Cluster != "X" || shot.Hex(cell.FG) != expected || shot.Hex(cell.BG) != expected {
					t.Fatalf("color %d cell=%+v expected=%s", i, cell, expected)
				}
			}
		})
	}
}
