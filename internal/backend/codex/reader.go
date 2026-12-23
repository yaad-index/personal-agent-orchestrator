package codex

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// Reader reads the interactive CLI's JSONL rollout, shared by replay,
// live output and the context gauge. It holds no per-agent mutable state.
type Reader struct {
	weeklyOnly  bool
	report      func(core.BudgetFigure, time.Time)
	unsupported func(time.Time)
	limited     func(time.Time)
}

func (Reader) Format() string { return Name }

type record struct {
	Timestamp time.Time `json:"timestamp"`
	Type      string    `json:"type"`
	Payload   struct {
		TurnID     string          `json:"turn_id"`
		Error      json.RawMessage `json:"error"`
		RateLimits json.RawMessage `json:"rate_limits"`
		Type       string          `json:"type"`
		ID         string          `json:"id"`
		Name       string          `json:"name"`
		CallID     string          `json:"call_id"`
		Arguments  json.RawMessage `json:"arguments"`
		Input      string          `json:"input"`
		Output     json.RawMessage `json:"output"`
		Item       struct {
			ID      string `json:"id"`
			Type    string `json:"type"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"item"`
	} `json:"payload"`
}

// Parse uses completed chat items only. Their response_item copies, injected
// environment messages and task_complete summaries must not reach chat.
func (rd Reader) Parse(line []byte) ([]core.Entry, error) {
	var r record
	if err := json.Unmarshal(line, &r); err != nil {
		return nil, err
	}
	p := r.Payload
	e := core.Entry{Time: r.Timestamp, ID: p.ID, ToolID: p.CallID}
	switch r.Type {
	case "event_msg":
		if p.Type == "token_count" && rd.report != nil && !r.Timestamp.IsZero() {
			switch f, status := limits(p.RateLimits, rd.weeklyOnly); status {
			case knownLimits:
				rd.report(f, r.Timestamp)
			case unsupportedWindows:
				if rd.unsupported != nil {
					rd.unsupported(r.Timestamp)
				}
			}
		}
		if p.Type == "task_complete" && len(p.Error) != 0 {
			// Terminal errors can include credentials or request bodies.
			// Report only a fixed description, never the provider text.
			var failure *struct {
				Code json.RawMessage `json:"codex_error_info"`
			}
			if json.Unmarshal(p.Error, &failure) != nil || failure == nil {
				return nil, nil
			}
			e.Kind, e.Type, e.ID, e.IsError = core.KindOther, p.Type, p.TurnID, true
			e.Text = "Codex could not finish the turn. Inspect the pane and check completed work before retrying."
			limited := false
			switch {
			case string(failure.Code) == `"usage_limit_exceeded"`:
				limited = true
				e.Text = "Codex reached a usage limit. Check the allowance and completed work before retrying."
			case terminalThrottle(failure.Code):
				limited = true
				e.Text = "Codex reached a rate limit. Check completed work before retrying."
			case string(failure.Code) == `"unauthorized"`:
				e.Text = "Codex could not finish the turn because authorization failed. Check sign-in and completed work before retrying."
			}
			if limited && rd.limited != nil && !r.Timestamp.IsZero() && p.TurnID != "" {
				rd.limited(r.Timestamp)
			}
			return []core.Entry{e}, nil
		}
		if p.Type != "item_completed" {
			return nil, nil
		}
		switch p.Item.Type {
		case "UserMessage":
			e.Role = "user"
		case "AgentMessage":
			e.Role = "assistant"
		default:
			return nil, nil
		}
		var text []string
		for _, c := range p.Item.Content {
			if c.Text != "" {
				text = append(text, c.Text)
			}
		}
		if len(text) == 0 {
			return nil, nil
		}
		e.ID, e.Kind, e.Text = p.Item.ID, core.KindMessage, strings.Join(text, "\n")
	case "response_item":
		switch p.Type {
		case "function_call", "custom_tool_call":
			e.Kind, e.Tool = core.KindToolCall, p.Name
			if p.Type == "custom_tool_call" {
				e.Text = p.Input
			} else if len(p.Arguments) > 0 {
				if err := json.Unmarshal(p.Arguments, &e.Text); err != nil {
					return nil, err
				}
			}
		case "function_call_output", "custom_tool_call_output":
			e.Kind = core.KindToolResult
			e.Text = resultText(p.Output)
		default:
			return nil, nil
		}
	default:
		return nil, nil
	}
	return []core.Entry{e}, nil
}

// A structured result can also contain inline media or encrypted data.
// Only the text blocks belong in the mirror.
func resultText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var parts []string
	for _, block := range blocks {
		if block.Type == "input_text" {
			parts = append(parts, block.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// Read reports the last model request, never cumulative session usage.
// Only task_complete ends a turn, since a tool call can also consume tokens.
func (Reader) Read(line []byte) (core.ContextReading, bool) {
	var r struct {
		Type    string `json:"type"`
		Payload struct {
			Type string `json:"type"`
			Info struct {
				Last struct {
					Tokens int `json:"total_tokens"`
				} `json:"last_token_usage"`
			} `json:"info"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &r) != nil {
		return core.ContextReading{}, false
	}
	if r.Type == "compacted" {
		return core.ContextReading{Compacted: true}, true
	}
	if r.Type == "event_msg" {
		switch r.Payload.Type {
		case "token_count":
			n := r.Payload.Info.Last.Tokens
			return core.ContextReading{Tokens: n}, n > 0
		case "task_complete":
			return core.ContextReading{TurnEnded: true}, true
		}
	}
	return core.ContextReading{}, false
}

// Codex can report a throttle directly or as the final HTTP status
// after retrying. Other retry failures say nothing about rate limits.
func terminalThrottle(code json.RawMessage) bool {
	if string(code) == `"rate_limit_exceeded"` {
		return true
	}
	var failure struct {
		Attempts struct {
			Status int `json:"http_status_code"`
		} `json:"response_too_many_failed_attempts"`
	}
	return json.Unmarshal(code, &failure) == nil && failure.Attempts.Status == http.StatusTooManyRequests
}
