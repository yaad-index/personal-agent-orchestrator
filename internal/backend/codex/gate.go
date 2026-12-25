package codex

import (
	"encoding/json"
	"fmt"
	"strings"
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

// managedPolicy installs the operator's gate as the only hook source in a
// confined session. The policy belongs to this launch, never the host.
func managedPolicy(p core.Profile, l backend.Launch) (*backend.SystemPolicy, error) {
	g, err := launchGate(p, l)
	if err != nil {
		return nil, err
	}
	// A JSON string uses TOML-compatible escapes for quotes and control bytes.
	command, err := json.Marshal(g.command)
	if err != nil {
		return nil, err
	}
	return &backend.SystemPolicy{Path: "/etc/codex/requirements.toml", Data: []byte(fmt.Sprintf(`allow_managed_hooks_only = true
[features]
hooks = true
[[hooks.PreToolUse]]
matcher = ".*"
[[hooks.PreToolUse.hooks]]
type = "command"
command = %s
timeout = %d
`, command, g.timeout))}, nil
}

func managedGateReady(p core.Profile, l backend.Launch) bool {
	if l.PolicyMounted == nil {
		return false
	}
	policy, err := managedPolicy(p, l)
	return err == nil && l.PolicyMounted(*policy)
}

// AwaitingHookReview only labels a native prompt. It never authorizes a hook.
func (Adapter) AwaitingHookReview(pane string) bool {
	return strings.Contains(pane, "Hooks need review") && strings.Contains(pane, "Review hooks")
}
