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

func TestSessionPolicyKeepsToolGate(t *testing.T) {
	g := gateHook{command: "pao hook --backend=codex", timeout: 5}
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
