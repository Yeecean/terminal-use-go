package terminal

import (
	"context"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestMouseInputRealChild(t *testing.T) {
	for _, tc := range []struct{ mode, expected, via string }{
		{"sgr", "\x1b[<0;10;5M\x1b[<0;10;5m\x1b[<64;10;5M\x1b[<64;10;5M", "wheel"},
		{"legacy", "\x1b[M *%\x1b[M#*%\x1b[M`*%\x1b[M`*%", "wheel"},
		{"alt", "\x1b[A\x1b[A", "arrows"},
		{"none", "\r", "none"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			command := fmt.Sprintf("& '%s' '-test.run=TestInputHelper'", strings.ReplaceAll(exe, "'", "''"))
			env := map[string]string{"P1_INPUT_EXPECT_HEX": hex.EncodeToString([]byte(tc.expected)), "P1_INPUT_MOUSE": tc.mode}
			term, err := Start(Config{Command: &command, Env: env})
			if err != nil {
				t.Fatal(err)
			}
			defer term.Close()
			waitScreen(t, term, "P1-INPUT-READY")
			ctx := context.Background()
			if err = term.Click(ctx, 10, 5, true); err != nil {
				t.Fatal(err)
			}
			if err = term.Click(ctx, 1000, 5, true); err == nil {
				t.Fatal("accepted invalid coordinates")
			}
			if tc.mode == "sgr" || tc.mode == "legacy" {
				if err = term.Click(ctx, 10, 5, false); err != nil {
					t.Fatal(err)
				}
			} else if err = term.Click(ctx, 10, 5, false); err == nil {
				t.Fatal("click without tracking accepted")
			}
			via, err := term.Scroll(ctx, "up", 2, 10, 5)
			if tc.mode == "none" {
				if err == nil {
					t.Fatal("scroll at normal shell accepted")
				}
				if err = term.Press(ctx, "Enter", 1); err != nil {
					t.Fatal(err)
				}
			} else if err != nil || via != tc.via {
				t.Fatalf("scroll via=%q err=%v", via, err)
			}
			deadline, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			result, err := term.Wait(deadline)
			if err != nil || result.Err != nil || result.ExitCode != 0 {
				t.Fatalf("result=%+v err=%v screen=%q", result, err, term.Screen())
			}
			waitScreen(t, term, "P1-INPUT-OK")
		})
	}
}

func TestMouseLimits(t *testing.T) {
	if _, err := mouseEvent(0, 96, 1, false, false); err == nil {
		t.Fatal("legacy coordinate exceeds limit")
	}
	if got, err := mouseEvent(0, 96, 1, true, false); err != nil || got != "\x1b[<0;96;1M" {
		t.Fatalf("SGR=%q err=%v", got, err)
	}
}
