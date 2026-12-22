package terminal

import (
	"context"
	"strings"
)

const pasteStart = "\x1b[200~"
const pasteEnd = "\x1b[201~"

func normalizeText(text string) string {
	return strings.NewReplacer("\r\n", "\r", "\n", "\r").Replace(text)
}

// TypeText sends literal text; line breaks act as Enter in the child.
func (t *Terminal) TypeText(ctx context.Context, text string) error {
	return t.Write(ctx, []byte(normalizeText(text)))
}

// Paste uses bracketed paste when the child enabled it; otherwise it returns
// false and sends normalized text as ordinary keystrokes.
func (t *Terminal) Paste(ctx context.Context, text string) (bool, error) {
	t.mu.Lock()
	bracketed := t.emu.GetModes()[2004]
	t.mu.Unlock()
	body := strings.ReplaceAll(normalizeText(text), pasteEnd, "")
	if bracketed {
		body = pasteStart + body + pasteEnd
	}
	return bracketed, t.Write(ctx, []byte(body))
}
