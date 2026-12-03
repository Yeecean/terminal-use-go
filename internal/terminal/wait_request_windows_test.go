package terminal

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func intPtr(v int) *int { return &v }

func TestWaitForImmediateAndPatternPriority(t *testing.T) {
	term := readyForSettle(t)
	if err := term.TypeText(context.Background(), "Write-Output ('p1-request-' + 42)\n"); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, term, "p1-request-42")
	pattern := `(?i)^P1-REQUEST-42$`
	result, err := term.WaitFor(context.Background(), WaitRequest{Pattern: &pattern, TimeoutMS: intPtr(0)})
	if err != nil || !result.Matched || result.TimedOut || !strings.Contains(strings.Join(result.Screen.Text, "\n"), "p1-request-42") {
		t.Fatalf("immediate match=%+v err=%v", result, err)
	}
	missing := `^p1-never$`
	result, err = term.WaitFor(context.Background(), WaitRequest{Until: "quiet", Pattern: &missing, QuietMS: intPtr(0), TimeoutMS: intPtr(0)})
	if err != nil || !result.TimedOut || result.Quiet || result.Matched {
		t.Fatalf("pattern priority=%+v err=%v", result, err)
	}
	result, err = term.WaitFor(context.Background(), WaitRequest{Until: "quiet", QuietMS: intPtr(0), TimeoutMS: intPtr(0)})
	if err != nil || !result.Quiet || result.TimedOut {
		t.Fatalf("immediate quiet=%+v err=%v", result, err)
	}
}

func TestWaitForTimeoutAndCommandExit(t *testing.T) {
	command := `Start-Sleep -Milliseconds 500; Write-Output ('p1-wait-exit-' + 42); cmd.exe /d /c exit 3`
	term, err := Start(Config{Command: &command})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	first, err := term.WaitFor(context.Background(), WaitRequest{TimeoutMS: intPtr(0)})
	if err != nil || !first.TimedOut || first.Exited {
		t.Fatalf("zero-time wait=%+v err=%v", first, err)
	}
	result, err := term.WaitFor(context.Background(), WaitRequest{})
	if err != nil || result.TimedOut || !result.Exited || result.Result.ExitCode != 3 || result.Result.Err != nil {
		t.Fatalf("command wait=%+v err=%v", result, err)
	}
	if !strings.Contains(strings.Join(result.Screen.Text, "\n"), "p1-wait-exit-42") {
		t.Fatalf("missing final screen: %+v", result.Screen)
	}
}

func TestWaitForBoundariesAndCancel(t *testing.T) {
	term := readyForSettle(t)
	missing := `^p1-wait-never$`
	result, err := term.WaitFor(context.Background(), WaitRequest{Pattern: &missing, TimeoutMS: intPtr(80)})
	if err != nil || !result.TimedOut {
		t.Fatalf("timeout=%+v err=%v", result, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = term.WaitFor(ctx, WaitRequest{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel=%v", err)
	}
	for _, req := range []WaitRequest{{Until: "bad"}, {TimeoutMS: intPtr(-1)}, {TimeoutMS: intPtr(600001)}, {QuietMS: intPtr(10001)}, {Pattern: func() *string { s := "["; return &s }()}} {
		if _, err = term.WaitFor(context.Background(), req); err == nil {
			t.Errorf("accepted invalid request %+v", req)
		}
	}
}
