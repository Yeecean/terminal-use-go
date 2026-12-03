package mcp

import (
	"bytes"
	"context"
	"fmt"
	"image/png"
	"os"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"terminal-use-go/internal/terminal"
)

const inlineLimit = 2 * 1024 * 1024

type screenshotArgs struct {
	SessionID int     `json:"sessionId"`
	Page      *int    `json:"page"`
	FilePath  *string `json:"filePath"`
}

func (s *Server) screenshot(ctx context.Context, _ *sdk.CallToolRequest, a screenshotArgs) (*sdk.CallToolResult, any, error) {
	sess, notice, err := s.prepare(ctx, a.SessionID, true)
	if err != nil || notice != nil {
		return notice, nil, err
	}
	term, err := sess.View()
	if err != nil {
		return nil, nil, err
	}
	image, err := term.ScreenshotPNG(ptr(a.Page, 0), nil)
	if err != nil {
		return nil, nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, nil, err
	}
	config, err := png.DecodeConfig(bytes.NewReader(image.PNG))
	if err != nil {
		return nil, nil, err
	}
	message := fmt.Sprintf("%s\n\nRendered %dx%d PNG (%d bytes) for page %d.", formatState(image.State), config.Width, config.Height, len(image.PNG), image.Page)
	result, err := imageResult(image.PNG, ptr(a.FilePath, ""), message, "terminal-use-*.png")
	return result, nil, err
}

type clickArgs struct {
	SessionID int     `json:"sessionId"`
	Col       int     `json:"col"`
	Row       int     `json:"row"`
	Preview   *bool   `json:"preview"`
	FilePath  *string `json:"filePath"`
	IdleMs    *int    `json:"idleMs"`
	MaxWaitMs *int    `json:"maxWaitMs"`
}

func (s *Server) click(ctx context.Context, _ *sdk.CallToolRequest, a clickArgs) (*sdk.CallToolResult, any, error) {
	sess, notice, err := s.prepare(ctx, a.SessionID, false)
	if err != nil || notice != nil {
		return notice, nil, err
	}
	if !ptr(a.Preview, true) {
		result, e := performInput(ctx, sess, a.IdleMs, a.MaxWaitMs, fmt.Sprintf("Clicked at (col %d, row %d).", a.Col, a.Row), func(t *terminal.Terminal) error { return t.Click(ctx, a.Col, a.Row, false) })
		if e != nil && strings.Contains(e.Error(), "mouse tracking is not enabled") {
			result = text(fmt.Sprintf("(col %d, row %d): the foreground program has not enabled mouse tracking, so a click would just print escape sequences as visible text. This is usually the case at a plain shell prompt. Inside a TUI (vim with `set mouse=a`, fzf, lazygit, less, etc.) mouse mode is auto-enabled on startup. If you genuinely want to print the click sequence (e.g. testing), use terminal_type directly.", a.Col, a.Row))
			result.IsError = true
			return result, nil, nil
		}
		return result, nil, e
	}
	var image terminal.Screenshot
	err = sess.Use(ctx, func(t *terminal.Terminal) error {
		if e := t.Click(ctx, a.Col, a.Row, true); e != nil {
			return e
		}
		var e error
		image, e = t.ScreenshotPNG(0, &terminal.Point{Col: a.Col, Row: a.Row})
		return e
	})
	if err != nil {
		return nil, nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, nil, err
	}
	config, err := png.DecodeConfig(bytes.NewReader(image.PNG))
	if err != nil {
		return nil, nil, err
	}
	message := fmt.Sprintf("PREVIEW: click at (col %d, row %d). No click was sent. Set `preview: false` to execute.\n\n%s\n\nRendered %dx%d preview PNG (%d bytes).", a.Col, a.Row, formatState(image.State), config.Width, config.Height, len(image.PNG))
	result, err := imageResult(image.PNG, ptr(a.FilePath, ""), message, "terminal-use-click-preview-*.png")
	return result, nil, err
}
func imageResult(data []byte, path, message, pattern string) (*sdk.CallToolResult, error) {
	_, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("invalid PNG: %w", err)
	}
	if path != "" {
		if err = os.WriteFile(path, data, 0666); err != nil {
			return nil, err
		}
		return text(message + "\nSaved to " + path + "."), nil
	}
	if len(data) > inlineLimit {
		file, err := os.CreateTemp("", pattern)
		if err != nil {
			return nil, err
		}
		path = file.Name()
		_, writeErr := file.Write(data)
		closeErr := file.Close()
		if writeErr != nil || closeErr != nil {
			_ = os.Remove(path)
			if writeErr != nil {
				return nil, writeErr
			}
			return nil, closeErr
		}
		return text(message + "\nSaved to " + path + "."), nil
	}
	return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: message}, &sdk.ImageContent{MIMEType: "image/png", Data: data}}}, nil
}
