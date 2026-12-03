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

func TestKeySequence(t *testing.T) {
	for _, tc := range []struct {
		key  string
		app  bool
		want string
	}{
		{"Enter", false, "\r"}, {"Ctrl+C", false, "\x03"}, {"ArrowUp", false, "\x1b[A"}, {"ArrowUp", true, "\x1bOA"},
		{"Shift+Tab", false, "\x1b[Z"}, {"Ctrl+Shift+ArrowLeft", false, "\x1b[1;6D"},
		{"F5", false, "\x1b[15~"}, {"Alt+Shift+A", false, "\x1bA"}, {"Ctrl+?", false, "\x7f"},
	} {
		got, err := keySequence(tc.key, tc.app)
		if err != nil || got != tc.want {
			t.Errorf("%q app=%v: %q err=%v want=%q", tc.key, tc.app, got, err, tc.want)
		}
	}
	for _, key := range []string{"", "Foo+Left", "Shift+Enter", "a", "Ctrl+Alt+Tab"} {
		if _, err := keySequence(key, false); err == nil {
			t.Errorf("accepted invalid key %q", key)
		}
	}
}

func TestPressRealChild(t *testing.T) {
	for _, app := range []bool{false, true} {
		t.Run(fmt.Sprint(app), func(t *testing.T) {
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			command := fmt.Sprintf("& '%s' '-test.run=TestInputHelper'", strings.ReplaceAll(exe, "'", "''"))
			arrow := "\x1b[A"
			if app {
				arrow = "\x1bOA"
			}
			expected := "\r\x03" + strings.Repeat(arrow, 2) + "\x1b[Z\x1b[1;6D"
			env := map[string]string{"P1_INPUT_EXPECT_HEX": hex.EncodeToString([]byte(expected))}
			if app {
				env["P1_INPUT_APPLICATION"] = "1"
			}
			term, err := Start(Config{Command: &command, Env: env})
			if err != nil {
				t.Fatal(err)
			}
			defer term.Close()
			waitScreen(t, term, "P1-INPUT-READY")
			for _, press := range []struct {
				key   string
				count int
			}{{"Enter", 1}, {"Ctrl+C", 1}, {"ArrowUp", 2}, {"Shift+Tab", 1}, {"Ctrl+Shift+ArrowLeft", 1}} {
				if err = term.Press(context.Background(), press.key, press.count); err != nil {
					t.Fatalf("press %s: %v", press.key, err)
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			result, err := term.Wait(ctx)
			if err != nil || result.Err != nil || result.ExitCode != 0 {
				t.Fatalf("result=%+v err=%v screen=%q", result, err, term.Screen())
			}
			waitScreen(t, term, "P1-INPUT-OK")
		})
	}
}
