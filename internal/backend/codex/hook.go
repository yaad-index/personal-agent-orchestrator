package codex

import (
	"encoding/json"
	"errors"
	"io"

	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
)

// Only forward known equivalent actions to pao's stored rules. Native edit
// and other tool payloads need their own mapping before they can be enabled.
func (Adapter) ParseHook(r io.Reader) (backend.HookCall, error) {
	var h struct {
		Event string          `json:"hook_event_name"`
		Tool  string          `json:"tool_name"`
		Input json.RawMessage `json:"tool_input"`
	}
	data, err := io.ReadAll(io.LimitReader(r, 4<<20+1))
	if err != nil || len(data) > 4<<20 || json.Unmarshal(data, &h) != nil || h.Event != "PreToolUse" || len(h.Input) == 0 || h.Input[0] != '{' {
		return backend.HookCall{}, errors.New("invalid codex pre-tool hook")
	}
	if !action.IsMCP(h.Tool) && h.Tool != action.ShellTool {
		return backend.HookCall{}, errors.New("unsupported codex tool")
	}
	return backend.HookCall{Tool: h.Tool, Input: h.Input}, nil
}

func (Adapter) HookReply(allow bool, reason string) []byte {
	decision := "deny"
	if allow {
		decision = "allow"
	}
	b, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]string{"hookEventName": "PreToolUse", "permissionDecision": decision, "permissionDecisionReason": reason}})
	return b
}
