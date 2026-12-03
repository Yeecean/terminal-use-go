package terminal

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/dlclark/regexp2"
)

type patternMatcher struct {
	re      *regexp2.Regexp
	unicode bool
}

func (p *patternMatcher) MatchString(text string) (bool, error) {
	if !p.unicode {
		text = ecmaCodeUnits(text, false)
	}
	return p.re.MatchString(text)
}

// ECMAScript without u treats each UTF-16 surrogate as a separate character.
// Private supplementary runes represent those code units inside regexp2.
func ecmaCodeUnits(text string, expression bool) string {
	var out strings.Builder
	for i := 0; i < len(text); {
		if expression && text[i] == '\\' && i+1 < len(text) {
			if text[i+1] == 'u' && i+6 <= len(text) {
				value, err := strconv.ParseUint(text[i+2:i+6], 16, 16)
				if err == nil && value >= 0xd800 && value <= 0xdfff {
					out.WriteRune(rune(0xf0000 + value))
					i += 6
					continue
				}
			}
			out.WriteByte(text[i])
			i++
			_, size := utf8.DecodeRuneInString(text[i:])
			out.WriteString(text[i : i+size])
			i += size
			continue
		}
		r, size := utf8.DecodeRuneInString(text[i:])
		i += size
		if r > 0xffff {
			hi, lo := utf16.EncodeRune(r)
			out.WriteRune(0xf0000 + hi)
			out.WriteRune(0xf0000 + lo)
		} else {
			out.WriteRune(r)
		}
	}
	return out.String()
}

func compilePattern(pattern string) (*patternMatcher, error) {
	if pattern == "" {
		return nil, errors.New("pattern is required")
	}
	flags := regexp2.RegexOptions(regexp2.ECMAScript | regexp2.Multiline)
	if strings.HasPrefix(pattern, "(?") {
		if end := strings.IndexByte(pattern, ')'); end > 2 {
			prefix := pattern[2:end]
			if strings.Trim(prefix, "imsu") == "" {
				for _, flag := range prefix {
					switch flag {
					case 'i':
						flags |= regexp2.IgnoreCase
					case 'm':
						flags |= regexp2.Multiline
					case 's':
						flags |= regexp2.Singleline
					case 'u':
						flags |= regexp2.Unicode
					}
				}
				pattern = pattern[end+1:]
			}
		}
	}
	unicodeMode := flags&regexp2.Unicode != 0
	if !unicodeMode {
		pattern = ecmaCodeUnits(pattern, true)
	}
	re, err := regexp2.Compile(pattern, flags)
	if err != nil {
		return nil, fmt.Errorf("invalid pattern: %w", err)
	}
	re.MatchTimeout = 100 * time.Millisecond
	return &patternMatcher{re: re, unicode: unicodeMode}, nil
}

// ValidatePattern compiles a pattern without waiting or modifying the terminal.
func ValidatePattern(pattern string) error { _, err := compilePattern(pattern); return err }

// WaitPattern observes the active viewport and at most 200 preceding rows.
func (t *Terminal) WaitPattern(ctx context.Context, pattern string) (WaitOutcome, error) {
	if ctx == nil {
		return WaitOutcome{}, errors.New("context is required")
	}
	re, err := compilePattern(pattern)
	if err != nil {
		return WaitOutcome{}, err
	}
	return t.waitPattern(ctx, re)
}

func (t *Terminal) waitPattern(ctx context.Context, re *patternMatcher) (WaitOutcome, error) {
	for {
		if err := ctx.Err(); err != nil {
			return WaitOutcome{}, err
		}
		t.mu.Lock()
		activity := t.activity
		rows := min(1000, t.emu.Height()+200)
		t.mu.Unlock()
		page, err := t.readWindow(rows, 0, true, false)
		if err != nil {
			return WaitOutcome{}, err
		}
		matched, err := re.MatchString(strings.Join(page.Text, "\n"))
		if err != nil {
			return WaitOutcome{}, fmt.Errorf("match pattern: %w", err)
		}
		if matched {
			return WaitOutcome{Matched: true}, nil
		}
		select {
		case <-ctx.Done():
			return WaitOutcome{}, ctx.Err()
		case <-activity:
		case <-t.done:
			// The final output may have arrived after the preceding snapshot.
			final, err := t.readWindow(rows, 0, true, false)
			if err != nil {
				return WaitOutcome{}, err
			}
			matched, err := re.MatchString(strings.Join(final.Text, "\n"))
			if err != nil {
				return WaitOutcome{}, fmt.Errorf("match pattern: %w", err)
			}
			if matched {
				return WaitOutcome{Matched: true}, nil
			}
			result, _ := t.Wait(context.Background())
			return WaitOutcome{Exited: true, Result: result}, nil
		}
	}
}
