package codex

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
)

const shellHookEnv = "PAO_CODEX_SHELL_WORKDIR"
const editHookEnv = "PAO_CODEX_WORKSPACE_EDIT"

// A patch can affect several files. Preserve the entire native action for
// the gate so a shell command or single-file permission cannot cover it.
func (Adapter) ParseHook(r io.Reader) (backend.HookCall, error) {
	var h struct {
		Cwd    string          `json:"cwd"`
		Remote bool            `json:"tool_target_is_remote"`
		Event  string          `json:"hook_event_name"`
		Tool   string          `json:"tool_name"`
		Input  json.RawMessage `json:"tool_input"`
	}
	data, err := io.ReadAll(io.LimitReader(r, 4<<20+1))
	if err != nil || len(data) > 4<<20 || json.Unmarshal(data, &h) != nil || h.Event != "PreToolUse" || len(h.Input) == 0 || h.Input[0] != '{' {
		return backend.HookCall{}, errors.New("invalid codex pre-tool hook")
	}
	if dir := os.Getenv(shellHookEnv); dir != "" && h.Tool == action.ShellTool {
		var args struct{ Command string }
		if h.Remote || h.Cwd != dir || json.Unmarshal(h.Input, &args) != nil || strings.TrimSpace(args.Command) == "" {
			return backend.HookCall{}, errors.New("invalid codex shell invocation")
		}
	}
	if h.Tool == "apply_patch" && os.Getenv(editHookEnv) == "1" {
		var patch struct{ Command string }
		if json.Unmarshal(h.Input, &patch) != nil || !strings.HasPrefix(patch.Command, "*** Begin Patch\n") ||
			!strings.HasSuffix(strings.TrimSpace(patch.Command), "\n*** End Patch") {
			return backend.HookCall{}, errors.New("invalid codex patch")
		}
		return backend.HookCall{Tool: h.Tool, Input: h.Input}, nil
	}
	if !action.IsMCP(h.Tool) && h.Tool != action.ShellTool {
		return backend.HookCall{}, errors.New("unsupported codex tool")
	}
	return backend.HookCall{Tool: h.Tool, Input: h.Input}, nil
}

func (Adapter) HookReply(allow bool, reason string) []byte {
	if allow {
		// Native PreToolUse treats allow without updatedInput as a hook
		// error. Continue with the original input and native permissions.
		return []byte(`{}`)
	}
	b, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]string{"hookEventName": "PreToolUse", "permissionDecision": "deny", "permissionDecisionReason": reason}})
	return b
}
