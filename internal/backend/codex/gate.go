package codex

import (
	"encoding/json"
	"fmt"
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

// policy renders the same blocking hook for a managed worker.
func (g gateHook) policy() []byte {
	// JSON string escaping is valid in a TOML basic string, including
	// control characters for which Go's %q can emit an invalid escape.
	command, _ := json.Marshal(g.command)
	return fmt.Appendf(nil, `allow_managed_hooks_only = true
[features]
hooks = true
[[hooks.PreToolUse]]
matcher = ".*"
[[hooks.PreToolUse.hooks]]
type = "command"
command = %s
timeout = %d
`, command, g.timeout)
}

// Require exactly one synchronous managed hook with the expected identity.
func (gate gateHook) matches(raw json.RawMessage, work string) bool {
	var result struct {
		Data []struct {
			Cwd              string
			Errors, Warnings []json.RawMessage
			Hooks            []struct {
				EventName, HandlerType, Command, Matcher string
				SourcePath, Source, TrustStatus          string
				Enabled, IsManaged                       bool
				Async                                    *bool
				TimeoutSec                               int
			}
		}
	}
	if gate.command == "" || gate.timeout < 1 || json.Unmarshal(raw, &result) != nil || len(result.Data) != 1 {
		return false
	}
	d := result.Data[0]
	if d.Cwd != work || len(d.Hooks) != 1 || d.Errors == nil || d.Warnings == nil || len(d.Errors)+len(d.Warnings) != 0 {
		return false
	}
	h := d.Hooks[0]
	return h.EventName == "preToolUse" && h.HandlerType == "command" &&
		h.Command == gate.command && h.Matcher == ".*" && h.TimeoutSec == gate.timeout &&
		h.Async != nil && !*h.Async && h.Enabled && h.IsManaged && h.TrustStatus == "managed" &&
		h.Source == "system" && h.SourcePath == "/etc/codex/requirements.toml"
}

// A native launch with a shared history gets one writable file mounted
// at this fixed path. Never write session metadata into the project.
const launchEvents = "/opt/pao-session-events"

func (g gateHook) sessionPolicy() []byte {
	return fmt.Appendf(g.policy(), `[[hooks.SessionStart]]
matcher = "startup"
[[hooks.SessionStart.hooks]]
type = "command"
command = "cat >> %s"
timeout = 5
`, launchEvents)
}
