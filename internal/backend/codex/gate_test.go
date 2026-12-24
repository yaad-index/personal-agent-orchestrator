package codex

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
)

const fixtureGateCommand = "PAO_AGENT_TOKEN=tok-worker PAO_GATE_SOCKET=/run/gate/sock /opt/pao hook --within=3s --backend=codex || exit 2"

func fixtureGate() gateHook { return gateHook{command: fixtureGateCommand, timeout: 5} }

func TestLaunchGate(t *testing.T) {
	p, l := fixture(t, t.TempDir())
	p.Startup.Command += editOption + shellOption
	p.Workdir += "/project owner's folder"
	l.Hook = `"/opt/pao bin" hook --within=90s`
	l.HookTimeout = 120 * time.Second
	g, err := launchGate(p, l)
	require.NoError(t, err)
	require.Equal(t, shellHookEnv+"="+backend.ShellQuote(p.Workdir)+" "+editHookEnv+"=1 "+l.Hook+" || exit 2", g.command)
	require.Equal(t, 120, g.timeout)
	data, err := gateDefinition(p, l)
	require.NoError(t, err)
	cmd, err := json.Marshal(g.command)
	require.NoError(t, err)
	require.JSONEq(t, `{"hooks":{"PreToolUse":[{"matcher":".*","hooks":[{"type":"command","command":`+string(cmd)+`,"timeout":120}]}]}}`, string(data))
	require.Contains(t, string(g.policy()), "command = "+string(cmd)+"\ntimeout = 120\n")
	l.Hook = ""
	_, err = launchGate(p, l)
	require.ErrorIs(t, err, backend.ErrNoHook)
}

const managedHookJSON = `{"eventName":"preToolUse","handlerType":"command","command":"` + fixtureGateCommand + `","matcher":".*","timeoutSec":5,"async":false,"enabled":true,"isManaged":true,"source":"system","sourcePath":"/etc/codex/requirements.toml","trustStatus":"managed"}`
const managedGateJSON = `{"data":[{"cwd":"/work","errors":[],"warnings":[],"hooks":[` + managedHookJSON + `]}]}`

func TestManagedGatePreflight(t *testing.T) {
	const hook, good = managedHookJSON, managedGateJSON
	require.True(t, fixtureGate().matches([]byte(good), "/work"))
	require.False(t, fixtureGate().matches(nil, "/work"))
	for _, tc := range []struct{ name, from, to string }{
		{"missing", hook, ""},
		{"extra", hook, hook + "," + hook},
		{"modified", fixtureGateCommand, "true"},
		{"disabled", `"enabled":true`, `"enabled":false`},
		{"async", `"async":false`, `"async":true`},
		{"unknown blocking", `"async":false,`, ""},
		{"wrong event", "preToolUse", "postToolUse"},
		{"partial matcher", ".*", "Read"},
		{"timeout", `"timeoutSec":5`, `"timeoutSec":1`},
		{"wrong directory", "/work", "/other"},
		{"project", "system", "project"},
		{"trust", "managed", "untrusted"},
		{"error", `"errors":[]`, `"errors":[{}]`},
		{"warning", `"warnings":[]`, `"warnings":["warning"]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := []byte(strings.Replace(good, tc.from, tc.to, 1))
			require.True(t, json.Valid(raw))
			require.False(t, fixtureGate().matches(raw, "/work"))
		})
	}
}

func TestSessionPolicyKeepsToolGate(t *testing.T) {
	g := fixtureGate()
	start, ok := strings.CutPrefix(string(g.sessionPolicy()), string(g.policy()))
	require.True(t, ok)
	require.Equal(t, `[[hooks.SessionStart]]
matcher = "startup"
[[hooks.SessionStart.hooks]]
type = "command"
command = "cat >> /opt/pao-session-events"
timeout = 5
`, start)
}

// policy renders a gate for the native contract fixtures.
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
