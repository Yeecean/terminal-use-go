package terminal

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

// keySequence follows terminal-use v0.2.1's legacy xterm key encoding.
func keySequence(spec string, application bool) (string, error) {
	pieces := strings.Split(spec, "+")
	parts := make([]string, 0, len(pieces))
	for _, p := range pieces {
		if p = strings.TrimSpace(p); p != "" {
			parts = append(parts, p)
		}
	}
	if len(parts) == 0 {
		return "", fmt.Errorf("invalid key %q", spec)
	}
	var ctrl, alt, shift, meta bool
	for _, p := range parts[:len(parts)-1] {
		switch strings.ToLower(p) {
		case "ctrl", "control":
			ctrl = true
		case "alt", "option":
			alt = true
		case "shift":
			shift = true
		case "meta", "cmd", "command", "super", "win":
			meta = true
		default:
			return "", fmt.Errorf("unknown modifier %q", p)
		}
	}
	base := parts[len(parts)-1]
	lower := strings.ToLower(base)
	mod := 1
	if shift {
		mod++
	}
	if alt {
		mod += 2
	}
	if ctrl {
		mod += 4
	}
	if meta {
		mod += 8
	}
	switch lower {
	case "tab":
		if shift && mod == 2 {
			return "\x1b[Z", nil
		}
		if mod == 1 {
			return "\t", nil
		}
	case "enter", "return":
		if mod == 1 {
			return "\r", nil
		}
		if mod == 3 {
			return "\x1b\r", nil
		}
	case "escape", "esc":
		if mod == 1 {
			return "\x1b", nil
		}
	case "backspace":
		if mod == 1 {
			return "\x7f", nil
		}
		if mod == 3 {
			return "\x1b\x7f", nil
		}
	case "space":
		if mod == 5 {
			return "\x00", nil
		}
		if mod == 1 {
			return " ", nil
		}
	default:
		arrows := map[string]string{"arrowup": "A", "up": "A", "arrowdown": "B", "down": "B", "arrowright": "C", "right": "C", "arrowleft": "D", "left": "D", "home": "H", "end": "F"}
		if letter, ok := arrows[lower]; ok {
			if mod == 1 {
				if application {
					return "\x1bO" + letter, nil
				}
				return "\x1b[" + letter, nil
			}
			return "\x1b[1;" + strconv.Itoa(mod) + letter, nil
		}
		tildes := map[string]int{"insert": 2, "delete": 3, "pageup": 5, "pagedown": 6, "f5": 15, "f6": 17, "f7": 18, "f8": 19, "f9": 20, "f10": 21, "f11": 23, "f12": 24}
		if n, ok := tildes[lower]; ok {
			if mod == 1 {
				return fmt.Sprintf("\x1b[%d~", n), nil
			}
			return fmt.Sprintf("\x1b[%d;%d~", n, mod), nil
		}
		functions := map[string]string{"f1": "P", "f2": "Q", "f3": "R", "f4": "S"}
		if letter, ok := functions[lower]; ok {
			if mod == 1 {
				return "\x1bO" + letter, nil
			}
			return "\x1b[1;" + strconv.Itoa(mod) + letter, nil
		}
		if len(base) == 1 {
			c := base[0]
			if c >= 'A' && c <= 'Z' {
				c += 32
			}
			if c >= 'a' && c <= 'z' {
				if mod == 5 {
					return string([]byte{c - 'a' + 1}), nil
				}
				if mod == 3 {
					return "\x1b" + string(c), nil
				}
				if mod == 4 {
					return "\x1b" + strings.ToUpper(string(c)), nil
				}
				return "", fmt.Errorf("unsupported letter key %q", spec)
			}
			if mod == 5 {
				switch base {
				case "@":
					return "\x00", nil
				case "[":
					return "\x1b", nil
				case "\\":
					return "\x1c", nil
				case "]":
					return "\x1d", nil
				case "^":
					return "\x1e", nil
				case "_":
					return "\x1f", nil
				case "?":
					return "\x7f", nil
				}
			}
			if mod == 3 && c >= 0x21 && c <= 0x7e {
				return "\x1b" + base, nil
			}
		}
		return "", fmt.Errorf("unknown or unsupported key %q", spec)
	}
	return "", fmt.Errorf("unsupported modifier combination %q", spec)
}

// ValidateKey checks a key without sending input.
func ValidateKey(key string) error { _, err := keySequence(key, false); return err }

// Press sends one named key one to 1000 times using the current cursor mode.
func (t *Terminal) Press(ctx context.Context, key string, count int) error {
	if count < 1 || count > 1000 {
		return fmt.Errorf("key count must be 1–1000")
	}
	t.mu.Lock()
	application := t.emu.GetModes()[1]
	t.mu.Unlock()
	seq, err := keySequence(key, application)
	if err != nil {
		return err
	}
	return t.Write(ctx, []byte(strings.Repeat(seq, count)))
}
