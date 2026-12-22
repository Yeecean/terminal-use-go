package mcp

import (
	"context"
	"fmt"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"terminal-use-go/internal/terminal"
)

type waitArgs struct {
	SessionID int     `json:"sessionId"`
	Pattern   *string `json:"pattern"`
	Until     string  `json:"until"`
	TimeoutMs *int    `json:"timeoutMs"`
	QuietMs   *int    `json:"quietMs"`
}

func (s *Server) wait(ctx context.Context, req *sdk.CallToolRequest, a waitArgs) (*sdk.CallToolResult, any, error) {
	sess, notice, err := s.prepare(ctx, a.SessionID, true)
	if err != nil || notice != nil {
		return notice, nil, err
	}
	term, err := sess.View()
	if err != nil {
		return nil, nil, err
	}
	if token := req.Params.GetProgressToken(); token != nil {
		progressCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			timer := time.NewTimer(150 * time.Millisecond)
			defer timer.Stop()
			count := 0
			for {
				select {
				case <-progressCtx.Done():
					return
				case <-timer.C:
					message := "Waiting for the command to finish"
					if a.Pattern != nil {
						message = "Waiting for pattern"
					} else if a.Until == "quiet" {
						message = "Waiting for output to go quiet"
					}
					count++
					_ = req.Session.NotifyProgress(progressCtx, &sdk.ProgressNotificationParams{ProgressToken: token, Progress: float64(count), Message: message})
					timer.Reset(time.Second)
				}
			}
		}()
		defer func() { cancel(); <-done }()
	}
	result, err := term.WaitFor(ctx, terminal.WaitRequest{Until: a.Until, Pattern: a.Pattern, TimeoutMS: a.TimeoutMs, QuietMS: a.QuietMs})
	if err != nil {
		return nil, nil, err
	}
	ms := result.Elapsed.Milliseconds()
	var message string
	switch {
	case result.Exited:
		if term.IsCommand() {
			message = fmt.Sprintf("The command exited (exit code %d). Its final screen remains readable.", result.Result.ExitCode)
		} else {
			message = fmt.Sprintf("The shell exited (exit code %d). The next tool call will auto-respawn — re-issue your command if relevant.", result.Result.ExitCode)
		}
	case result.TimedOut && a.Pattern != nil:
		message = fmt.Sprintf("Timed out after %dms: pattern %s has not appeared.", ms, patternDisplay(*a.Pattern))
	case result.TimedOut && a.Until == "quiet":
		message = fmt.Sprintf("Timed out after %dms: output never stayed quiet for %dms.", ms, ptr(a.QuietMs, 1000))
	case result.TimedOut:
		message = fmt.Sprintf("Timed out after %dms: the command is still running. Call terminal_wait again to keep waiting, or terminal_press Ctrl+C to interrupt it.", ms)
	case result.Matched:
		message = fmt.Sprintf("Pattern %s matched after %dms.", patternDisplay(*a.Pattern), ms)
	case result.Fallback:
		message = fmt.Sprintf("Output has been quiet for a while after %dms. Could not check which process owns the terminal on this system, so this is a guess — confirm from the screen below.", ms)
	default:
		message = fmt.Sprintf("Output has been quiet for %dms, %dms after the call started.", ptr(a.QuietMs, 1000), ms)
	}
	return text(message + "\n\n" + render(result.Screen, true, true)), nil, nil
}

func patternDisplay(pattern string) string {
	flags := "m"
	if strings.HasPrefix(pattern, "(?") {
		if end := strings.IndexByte(pattern, ')'); end > 2 {
			prefix := pattern[2:end]
			if strings.Trim(prefix, "imsu") == "" {
				for _, f := range prefix {
					if !strings.ContainsRune(flags, f) {
						flags += string(f)
					}
				}
				pattern = pattern[end+1:]
			}
		}
	}
	return "/" + strings.ReplaceAll(pattern, "/", `\/`) + "/" + flags
}
