package claudecode

import (
	"encoding/json"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// ContextReader reads Claude Code's context usage from its transcript
// (ADR-0069 point 1). Each assistant record carries the usage of the request
// that produced it; the context that request was given is its input,
// cache-creation and cache-read tokens together. A compaction is recorded as a
// system record with the size of the context it left.
type ContextReader struct{}

var _ core.ContextReader = ContextReader{}

// Format implements core.ContextReader.
func (ContextReader) Format() string { return Format }

type usageRecord struct {
	Type            string `json:"type"`
	Subtype         string `json:"subtype"`
	IsSidechain     bool   `json:"isSidechain"`
	CompactMetadata *struct {
		PostTokens int `json:"postTokens"`
	} `json:"compactMetadata"`
	Message *struct {
		StopReason string `json:"stop_reason"`
		Usage      *struct {
			Input         int `json:"input_tokens"`
			CacheCreation int `json:"cache_creation_input_tokens"`
			CacheRead     int `json:"cache_read_input_tokens"`
		} `json:"usage"`
	} `json:"message"`
}

// Read implements core.ContextReader. A sidechain's usage is a subagent's
// context, not the agent's, so it says nothing; neither does an assistant
// record with no tokens at all, which the backend writes for a turn no model
// answered.
func (ContextReader) Read(line []byte) (core.ContextReading, bool) {
	var rec usageRecord
	if json.Unmarshal(line, &rec) != nil || rec.IsSidechain {
		return core.ContextReading{}, false
	}
	switch {
	case rec.Type == "system" && rec.Subtype == "compact_boundary":
		r := core.ContextReading{Compacted: true}
		if rec.CompactMetadata != nil {
			r.Tokens = rec.CompactMetadata.PostTokens
		}
		return r, true
	case rec.Type == "assistant" && rec.Message != nil && rec.Message.Usage != nil:
		u := rec.Message.Usage
		tokens := u.Input + u.CacheCreation + u.CacheRead
		if tokens <= 0 {
			return core.ContextReading{}, false
		}
		ended := rec.Message.StopReason != "" && rec.Message.StopReason != "tool_use"
		return core.ContextReading{Tokens: tokens, TurnEnded: ended}, true
	}
	return core.ContextReading{}, false
}

// TurnMetadata identifies bookkeeping that may follow a completed turn.
func (ContextReader) TurnMetadata(line []byte) bool {
	var rec struct {
		Type                  string
		Subtype               string
		IsSidechain           bool
		PreventedContinuation *bool
		HasBlockingError      *bool
		Attachment            struct{ Type, HookEvent string }
	}
	if json.Unmarshal(line, &rec) != nil || rec.IsSidechain {
		return false
	}
	switch rec.Type {
	case "system":
		if rec.Subtype != "stop_hook_summary" {
			return rec.Subtype == "turn_duration"
		}
		fallthrough
	case "stop_hook_summary":
		// Missing flags leave the hook outcome unknown.
		return rec.PreventedContinuation != nil && !*rec.PreventedContinuation &&
			rec.HasBlockingError != nil && !*rec.HasBlockingError
	case "attachment":
		return rec.Attachment.Type == "hook_success" && rec.Attachment.HookEvent == "Stop"
	}
	return false
}
