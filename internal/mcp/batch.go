package mcp

import (
	"context"
	"fmt"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"terminal-use-go/internal/terminal"
)

type batchAction struct {
	Type      string  `json:"type"`
	Text      *string `json:"text"`
	Key       *string `json:"key"`
	Count     *int    `json:"count"`
	Col       *int    `json:"col"`
	Row       *int    `json:"row"`
	Direction *string `json:"direction"`
	Amount    *int    `json:"amount"`
	Ms        *int    `json:"ms"`
	Pattern   *string `json:"pattern"`
	TimeoutMs *int    `json:"timeoutMs"`
}
type batchArgs struct {
	SessionID  int           `json:"sessionId"`
	Actions    []batchAction `json:"actions"`
	StepIdleMs *int          `json:"stepIdleMs"`
	IdleMs     *int          `json:"idleMs"`
	MaxWaitMs  *int          `json:"maxWaitMs"`
}

func validateBatch(actions []batchAction) error {
	for i, a := range actions {
		var err error
		switch a.Type {
		case "type", "paste":
			if a.Text == nil {
				err = fmt.Errorf("text is required")
			}
		case "press":
			if a.Key == nil {
				err = fmt.Errorf("key is required")
			} else {
				err = terminal.ValidateKey(*a.Key)
			}
		case "click":
			if a.Col == nil || a.Row == nil {
				err = fmt.Errorf("col and row are required")
			}
		case "scroll":
			if a.Direction == nil {
				err = fmt.Errorf("direction is required")
			}
		case "wait":
			if a.Pattern == nil && a.Ms == nil {
				err = fmt.Errorf("give ms or pattern")
			} else if a.Pattern != nil {
				err = terminal.ValidatePattern(*a.Pattern)
			}
		default:
			err = fmt.Errorf("unknown action")
		}
		if err != nil {
			return fmt.Errorf("action %d (%s): %v. Nothing was sent", i+1, a.Type, err)
		}
	}
	return nil
}
func (s *Server) batch(ctx context.Context, _ *sdk.CallToolRequest, a batchArgs) (*sdk.CallToolResult, any, error) {
	if err := validateBatch(a.Actions); err != nil {
		return nil, nil, err
	}
	sess, notice, err := s.prepare(ctx, a.SessionID, false)
	if err != nil || notice != nil {
		return notice, nil, err
	}
	var term *terminal.Terminal
	done := 0
	var failure error
	exited := false
	err = sess.Use(ctx, func(t *terminal.Terminal) error {
		term = t
		for i, action := range a.Actions {
			if err := ctx.Err(); err != nil {
				failure = err
				break
			}
			select {
			case <-t.Done():
				exited = true
			default:
			}
			if exited {
				break
			}
			if action.Type == "wait" {
				if action.Pattern != nil {
					timeout := ptr(action.TimeoutMs, 5000)
					result, e := t.WaitFor(ctx, terminal.WaitRequest{Pattern: action.Pattern, TimeoutMS: &timeout})
					if e != nil {
						failure = e
					} else if result.TimedOut {
						failure = fmt.Errorf("pattern %q did not appear within %dms", *action.Pattern, timeout)
					} else if result.Exited {
						exited = true
					}
				} else {
					timer := time.NewTimer(time.Duration(*action.Ms) * time.Millisecond)
					select {
					case <-ctx.Done():
						failure = ctx.Err()
					case <-t.Done():
						exited = true
					case <-timer.C:
					}
					timer.Stop()
				}
			} else {
				idle := ptr(a.StepIdleMs, 100)
				maxWait := 2000
				if i == len(a.Actions)-1 {
					idle = ptr(a.IdleMs, 200)
					maxWait = ptr(a.MaxWaitMs, 5000)
				}
				result, e := t.Perform(ctx, terminal.SettleOptions{Idle: millis(&idle), MaxWait: millis(&maxWait)}, func(c context.Context) error {
					switch action.Type {
					case "type":
						return t.TypeText(c, *action.Text)
					case "paste":
						_, e := t.Paste(c, *action.Text)
						return e
					case "press":
						return t.Press(c, *action.Key, ptr(action.Count, 1))
					case "click":
						return t.Click(c, *action.Col, *action.Row, false)
					case "scroll":
						cols, rows := t.Size()
						_, e := t.Scroll(c, *action.Direction, ptr(action.Amount, 3), ptr(action.Col, (cols+1)/2), ptr(action.Row, (rows+1)/2))
						return e
					}
					return nil
				})
				failure = e
				exited = result.Exited
			}
			if failure != nil {
				break
			}
			done++
			select {
			case <-t.Done():
				exited = true
			default:
			}
			if exited {
				break
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	var message string
	switch {
	case failure != nil:
		message = fmt.Sprintf("Stopped at action %d of %d (%s): %v. %d previous actions completed; later actions were not sent.", done+1, len(a.Actions), a.Actions[done].Type, failure, done)
	case exited && done < len(a.Actions):
		message = fmt.Sprintf("Stopped after action %d of %d: the process exited. The remaining actions were not sent.", done, len(a.Actions))
	case exited:
		message = fmt.Sprintf("Ran all %d actions; the process exited after the last one.", len(a.Actions))
	default:
		message = fmt.Sprintf("Ran all %d actions.", len(a.Actions))
	}
	win, err := term.Read(0, 0, true)
	if err != nil {
		return nil, nil, err
	}
	result := text(message + "\n\n" + render(win, true, true))
	result.IsError = failure != nil
	return result, nil, nil
}
