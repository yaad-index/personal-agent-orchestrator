package codex

import (
	"encoding/json"

	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// Derive the expected gate from the operator's launch settings. Neither
// a file in the user's home nor the server response defines what to trust.
type gateHook struct {
	command string
	timeout int
}

func launchGate(p core.Profile, l backend.Launch) (gateHook, error) {
	if l.Hook == "" {
		return gateHook{}, backend.ErrNoHook
	}
	if edits(p) || shellEnabled(p) {
		editFlag := "0"
		if edits(p) {
			editFlag = "1"
		}
		l.Hook = editHookEnv + "=" + editFlag + " " + l.Hook
		if shellEnabled(p) {
			l.Hook = shellHookEnv + "=" + backend.ShellQuote(p.Workdir) + " " + l.Hook
		}
	}
	return gateHook{command: l.Hook + " || exit 2", timeout: max(1, int(l.HookTimeout/time.Second))}, nil
}

// gateDefinition is shared by launch and adoption. A change to the
// command, access flags or timeout requires a new native review.
func gateDefinition(p core.Profile, l backend.Launch) ([]byte, error) {
	g, err := launchGate(p, l)
	if err != nil {
		return nil, err
	}
	hook := map[string]any{
		"type":    "command",
		"command": g.command,
		"timeout": g.timeout,
	}
	return json.Marshal(map[string]any{
		"hooks": map[string]any{
			"PreToolUse": []any{map[string]any{"matcher": ".*", "hooks": []any{hook}}},
		},
	})
}
