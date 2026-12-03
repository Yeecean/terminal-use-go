package terminal

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"

	uv "github.com/charmbracelet/ultraviolet"
	"tuios.dev/shot"
)

type Point struct{ Col, Row int }
type Screenshot struct {
	PNG           []byte
	MissingGlyphs []rune
	Page          int
	State         BufferState
}

type themeColors struct {
	fg, bg, cursor string
	ansi           string
}

func themePalette(name string) (*shot.Palette, shot.Color, error) {
	dark := themeColors{"cccccc", "1e1e1e", "ffffff", "000000 cd3131 0dbc79 e5e510 2472c8 bc3fbc 11a8cd e5e5e5 666666 f14c4c 23d18b f5f543 3b8eea d670d6 29b8db ffffff"}
	light := themeColors{"333333", "ffffff", "333333", "000000 cd3131 00bc00 949800 0451a5 bc05bc 0598bc 555555 666666 cd3131 14ce14 b5ba00 0451a5 bc05bc 0598bc a5a5a5"}
	solar := themeColors{"839496", "002b36", "93a1a1", "073642 dc322f 859900 b58900 268bd2 d33682 2aa198 eee8d5 002b36 cb4b16 586e75 657b83 839496 6c71c4 93a1a1 fdf6e3"}
	var theme themeColors
	switch name {
	case "", "dark":
		theme = dark
	case "light":
		theme = light
	case "solarized-dark":
		theme = solar
	case "solarized-light":
		theme = solar
		theme.fg = "657b83"
		theme.bg = "fdf6e3"
		theme.cursor = "586e75"
	default:
		return nil, shot.Color{}, fmt.Errorf("unknown terminal theme %q", name)
	}
	parse := func(s string) shot.Color { c, _ := shot.ParseHex(s); return c }
	palette := shot.XTermPalette()
	palette.FG = parse(theme.fg)
	palette.BG = parse(theme.bg)
	for i, c := range strings.Fields(theme.ansi) {
		palette.ANSI[i] = parse(c)
	}
	return palette, parse(theme.cursor), nil
}

var fallbackFont struct {
	sync.Once
	data []byte
}

func screenshotFrame() *shot.Frame {
	fallbackFont.Do(func() {
		windowsDir := os.Getenv("WINDIR")
		if windowsDir == "" {
			windowsDir = `C:\Windows`
		}
		fallbackFont.data, _ = os.ReadFile(filepath.Join(windowsDir, "Fonts", "msyh.ttc"))
	})
	frame := &shot.Frame{Mode: shot.FrameNone}
	if len(fallbackFont.data) > 0 {
		frame.Fallback = []shot.Font{{Data: fallbackFont.data}}
	}
	return frame
}

// screenshotGrid captures a fixed-size window while the terminal is locked.
func (t *Terminal) screenshotGrid(page int, marker *Point) (*shot.Grid, int, BufferState, error) {
	if page < 0 {
		return nil, 0, BufferState{}, fmt.Errorf("page must be nonnegative")
	}
	palette, cursorColor, err := themePalette(t.theme)
	if err != nil {
		return nil, 0, BufferState{}, err
	}
	t.mu.Lock()
	state := t.bufferStateLocked()
	width, height := state.Cols, state.Rows
	if width*height > 200000 {
		t.mu.Unlock()
		return nil, 0, BufferState{}, fmt.Errorf("screenshot exceeds 200000 cells")
	}
	if marker != nil && (page != 0 || marker.Col < 1 || marker.Row < 1 || marker.Col > width || marker.Row > height) {
		t.mu.Unlock()
		return nil, 0, BufferState{}, fmt.Errorf("invalid preview coordinate or page")
	}
	history := t.emu.ScrollbackLen()
	if t.emu.IsAltScreen() {
		history = 0
	}
	total := history + height
	pages := (total + height - 1) / height
	if page >= pages {
		page = pages - 1
	}
	end := total - 1 - page*height
	start := max(0, end-height+1)
	rows := make([]uv.Line, height)
	for row := 0; row < height && start+row <= end; row++ {
		y := start + row
		rows[row] = make(uv.Line, width)
		if y < history {
			copy(rows[row], t.emu.ScrollbackLine(y))
		} else {
			for x := 0; x < width; x++ {
				if c := t.emu.CellAt(x, y-history); c != nil {
					rows[row][x] = *c
				}
			}
		}
	}
	pos := t.emu.CursorPosition()
	cursorY := history + pos.Y - start
	hidden := t.emu.IsCursorHidden()
	t.mu.Unlock()
	grid := shot.NewGrid(width, height, palette.FG, palette.BG)
	for y, line := range rows {
		for x, c := range line {
			grid.Cells[y][x] = shot.MakeCell(c.Content, c.Width, c.Style, c.Link, palette)
		}
	}
	if !hidden && history+pos.Y >= start && history+pos.Y <= end && cursorY >= 0 && cursorY < height && pos.X >= 0 && pos.X < width {
		x := pos.X
		for x > 0 && rows[cursorY][x].Width == 0 {
			x--
		}
		cell := &grid.Cells[cursorY][x]
		cell.FG = palette.BG
		cell.BG = cursorColor
		cell.BGDefault = false
	}
	return grid, page, state, nil
}

// ScreenshotPNG captures the requested screen-sized history page. When marker
// is supplied, it draws a click preview on the current page without input.
func (t *Terminal) ScreenshotPNG(page int, marker *Point) (Screenshot, error) {
	grid, page, state, err := t.screenshotGrid(page, marker)
	if err != nil {
		return Screenshot{}, err
	}
	frame := screenshotFrame()
	missing, err := shot.MissingGlyphs(grid, frame)
	if err != nil {
		return Screenshot{}, err
	}
	img, err := shot.Raster(grid, frame)
	if err != nil {
		return Screenshot{}, err
	}
	if marker != nil {
		drawMarker(img, grid.Cols, grid.Rows, *marker)
	}
	png, err := shot.EncodePNG(img)
	if err != nil {
		return Screenshot{}, err
	}
	return Screenshot{PNG: png, MissingGlyphs: missing, Page: page, State: state}, nil
}

func drawMarker(img *image.RGBA, cols, rows int, point Point) {
	bounds := img.Bounds()
	cw := float64(bounds.Dx()) / float64(cols)
	ch := float64(bounds.Dy()) / float64(rows)
	cx := (float64(point.Col) - 0.5) * cw
	cy := (float64(point.Row) - 0.5) * ch
	radius := 1.4 * math.Max(cw, ch)
	minX, maxX := max(0, int(cx-radius-4)), min(bounds.Dx()-1, int(cx+radius+4))
	minY, maxY := max(0, int(cy-radius-4)), min(bounds.Dy()-1, int(cy+radius+4))
	magenta := color.RGBA{R: 255, B: 255, A: 255}
	black := color.RGBA{A: 255}
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			d := math.Abs(math.Hypot(float64(x)-cx, float64(y)-cy) - radius)
			if d <= 3 {
				img.SetRGBA(x+bounds.Min.X, y+bounds.Min.Y, black)
			}
			if d <= 1.5 || (math.Abs(float64(x)-cx) <= 2 && math.Abs(float64(y)-cy) <= 2) {
				img.SetRGBA(x+bounds.Min.X, y+bounds.Min.Y, magenta)
			}
		}
	}
}
