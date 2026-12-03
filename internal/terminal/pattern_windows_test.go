package terminal

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestPatternCompatibility(t *testing.T) {
	for _, tc := range []struct {
		pattern, text string
		want          bool
	}{
		{`(?i)^ready$`, "first\nREADY\nlast", true},
		{`(?s)first.*last`, "first\nlast", true},
		{`(?u)^\p{L}+$`, "中文", true},
		{`(?=foo)foo`, "foo", true},
		{`^(.)\1$`, "aa", true},
		{`(?i)^ready$`, "not ready", false},
		{`^.$`, "😀", false}, {`^..$`, "😀", true}, {`(?u)^.$`, "😀", true}, {`(?u)^..$`, "😀", false},
		{`^😀$`, "😀", true}, {`^\uD83D\uDE00$`, "😀", true},
		{`^😀+$`, "😀😀", false}, {`^(?:😀)+$`, "😀😀", true},
		{`^[😀]$`, "😀", false}, {`(?u)^[😀]$`, "😀", true}, {`^\uD83D.$`, "😀", true},
	} {
		re, err := compilePattern(tc.pattern)
		if err != nil {
			t.Errorf("compile %q: %v", tc.pattern, err)
			continue
		}
		got, err := re.MatchString(tc.text)
		if err != nil || got != tc.want {
			t.Errorf("pattern %q: match=%v err=%v want=%v", tc.pattern, got, err, tc.want)
		}
	}
	for _, p := range []string{"", "[", "(?=foo"} {
		if _, err := compilePattern(p); err == nil {
			t.Errorf("accepted invalid pattern %q", p)
		}
	}
}

func TestPatternBacktrackingTimeout(t *testing.T) {
	re, err := compilePattern(`^(a+)+$`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = re.MatchString(strings.Repeat("a", 20000) + "!"); err == nil {
		t.Fatal("expected regex timeout")
	}
}

func TestWaitPatternLiveAndCancelled(t *testing.T) {
	term := readyForSettle(t)
	var err error
	command := "Start-Sleep -Milliseconds 300; Write-Output ('p1-pattern-' + 42)\r"
	if err = term.Write(context.Background(), []byte(command)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	result, err := term.WaitPattern(ctx, `(?i)^P1-PATTERN-(?=42)42$`)
	if err != nil || !result.Matched {
		read, _ := term.Read(230, 0, true)
		t.Fatalf("match=%+v err=%v screen=%q read=%q", result, err, term.Screen(), read.Text)
	}
	timeout, stop := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer stop()
	if _, err = term.WaitPattern(timeout, `^never-a-marker$`); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout=%v", err)
	}
	if err = term.Write(context.Background(), []byte("Write-Output ('p1-after-cancel-' + 42)\r")); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, term, "p1-after-cancel-42")
}

func TestWaitPatternHistoryWindow(t *testing.T) {
	cmd := `(for /L %i in (1,1,250) do @echo history-%i) & exit /b 0`
	term, err := Start(Config{Shell: "cmd.exe", Command: &cmd, Cols: 80, Rows: 6})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if result, err := term.Wait(ctx); err != nil || result.Err != nil || result.ExitCode != 0 {
		t.Fatalf("exit=%+v err=%v", result, err)
	}
	matched, err := term.WaitPattern(ctx, `^history-100$`)
	if err != nil || !matched.Matched {
		t.Fatalf("historical match=%+v err=%v", matched, err)
	}
	outside, err := term.WaitPattern(ctx, `^history-1$`)
	if err != nil || outside.Matched || !outside.Exited {
		t.Fatalf("outside window=%+v err=%v", outside, err)
	}
}
