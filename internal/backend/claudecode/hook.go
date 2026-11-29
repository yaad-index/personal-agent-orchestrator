package claudecode

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// HookInput is what Claude Code's pre-tool-call hook (PreToolUse) is given on
// standard input: the tool about to run and its arguments.
type HookInput struct {
	Tool  string
	Input json.RawMessage
}

// ParseHookInput reads a PreToolUse hook payload.
func ParseHookInput(r io.Reader) (HookInput, error) {
	var in struct {
		Event string          `json:"hook_event_name"`
		Tool  string          `json:"tool_name"`
		Input json.RawMessage `json:"tool_input"`
	}
	if err := json.NewDecoder(io.LimitReader(r, 4<<20)).Decode(&in); err != nil {
		return HookInput{}, fmt.Errorf("hook input: %w", err)
	}
	if in.Event != "" && in.Event != "PreToolUse" {
		return HookInput{}, fmt.Errorf("hook input: unexpected event %q", in.Event)
	}
	if in.Tool == "" {
		return HookInput{}, errors.New("hook input: no tool_name")
	}
	return HookInput{Tool: in.Tool, Input: in.Input}, nil
}

// HookOutput is the JSON a PreToolUse hook prints to tell Claude Code what to
// do: "allow" lets the call run, "deny" blocks it and shows the agent the
// reason.
func HookOutput(allow bool, reason string) []byte {
	decision := "deny"
	if allow {
		decision = "allow"
	}
	b, _ := json.Marshal(map[string]any{
		"hookSpecificOutput": map[string]any{
			"hookEventName":            "PreToolUse",
			"permissionDecision":       decision,
			"permissionDecisionReason": reason,
		},
	})
	return b
}

// hooks is the "hooks" setting that installs command as a PreToolUse hook for
// every tool. timeoutSeconds is how long the backend waits for the hook: it has
// to outlast the operator's time to answer, or the backend gives up on the hook
// first.
//
// Claude Code lets a call through when its hook fails in any way but one: an
// exit status of 2 blocks it. So a hook that cannot run at all, its program
// gone or broken, would leave every call ungated; the command is run so that
// any failure of it exits 2, and the call is blocked. (A hook that outlasts
// timeoutSeconds is let through too, which is why pao's hook answers first.)
func hooks(command string, timeoutSeconds int) map[string]any {
	return map[string]any{
		"PreToolUse": []any{map[string]any{
			"matcher": "*",
			"hooks": []any{map[string]any{
				"type":    "command",
				"command": command + " || exit 2",
				"timeout": timeoutSeconds,
			}},
		}},
	}
}
