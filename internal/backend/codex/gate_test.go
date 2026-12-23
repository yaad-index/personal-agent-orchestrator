package codex

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
)

const fixtureGateCommand = "PAO_AGENT=worker PAO_GATE_SOCKET=/run/gate/sock /opt/pao hook --within=3s --backend=codex || exit 2"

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
