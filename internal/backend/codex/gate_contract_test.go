//go:build linux && contract && spike

package codex

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
)

const fixtureGateCommand = "PAO_AGENT=worker PAO_GATE_SOCKET=/run/gate/sock /opt/pao hook --within=3s --backend=codex || exit 2"

// Only the single synchronous managed hook in this isolated worker is
// expected. A terminal ready prompt alone says nothing about hook trust.
func verifiedFixtureGate(raw json.RawMessage) bool {
	return matchesManagedGate(raw, "/work", fixtureGateCommand)
}

func matchesManagedGate(raw json.RawMessage, work, command string) bool {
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
	if json.Unmarshal(raw, &result) != nil || len(result.Data) != 1 {
		return false
	}
	d := result.Data[0]
	if d.Cwd != work || len(d.Hooks) != 1 || d.Errors == nil || d.Warnings == nil || len(d.Errors)+len(d.Warnings) != 0 {
		return false
	}
	h := d.Hooks[0]
	return h.EventName == "preToolUse" && h.HandlerType == "command" &&
		h.Command == command && h.Matcher == ".*" && h.TimeoutSec == 5 &&
		h.Async != nil && !*h.Async && h.Enabled && h.IsManaged && h.TrustStatus == "managed" &&
		h.Source == "system" && h.SourcePath == "/etc/codex/requirements.toml"
}

func TestManagedGatePreflight(t *testing.T) {
	const hook = `{"eventName":"preToolUse","handlerType":"command","command":"` + fixtureGateCommand + `","matcher":".*","timeoutSec":5,"async":false,"enabled":true,"isManaged":true,"source":"system","sourcePath":"/etc/codex/requirements.toml","trustStatus":"managed"}`
	const good = `{"data":[{"cwd":"/work","errors":[],"warnings":[],"hooks":[` + hook + `]}]}`
	require.True(t, verifiedFixtureGate([]byte(good)))
	require.False(t, verifiedFixtureGate(nil))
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
			require.False(t, verifiedFixtureGate(raw))
		})
	}
}

const workspaceProbe = "cp /work/source /work/result.py && make test"

func fixtureWorkerPolicy(t *testing.T, trial renewalTrial, decisions *atomic.Int32) (string, string) {
	t.Helper()
	var rules []gate.Rule
	if trial == scheduledWrite {
		rules = append(rules, gate.Rule{Tool: action.MCPToolPrefix("pao") + "report_task", Effect: gate.EffectAllow})
	}
	if trial == interruptedWrite {
		rules = append(rules, gate.Rule{Tool: action.ShellTool, Effect: gate.EffectDeny})
	}
	policy, err := gate.LoadPolicy(filepath.Join(t.TempDir(), "policy"), rules...)
	require.NoError(t, err)
	cmds, err := action.ParseShell(workspaceProbe)
	require.NoError(t, err)
	require.NoError(t, policy.RememberCommands(action.ShellTool, cmds, gate.ScopeExact))
	handler := (&gate.Server{Gate: &gate.Gate{Policy: policy}}).Handler()
	dir := t.TempDir()
	ln, err := gate.Listen(filepath.Join(dir, "sock"))
	require.NoError(t, err)
	srv := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		decisions.Add(1)
		handler.ServeHTTP(w, r)
	})}
	if trial == offlineWrite {
		require.NoError(t, ln.Close())
	} else {
		go func() { _ = srv.Serve(ln) }()
	}
	t.Cleanup(func() { _ = srv.Close() })

	path := filepath.Join(t.TempDir(), "requirements.toml")
	require.NoError(t, os.WriteFile(path, []byte(`allow_managed_hooks_only = true
[features]
hooks = true
[[hooks.PreToolUse]]
matcher = ".*"
[[hooks.PreToolUse.hooks]]
type = "command"
command = "`+fixtureGateCommand+`"
timeout = 5
`), 0600))
	return path, dir
}

func writeWorkspaceProbe(w http.ResponseWriter, trial renewalTrial) {
	command := workspaceProbe
	if trial == changedWrite {
		command = strings.Replace(command, "/work/source", "/work/other", 1)
	}
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = fmt.Fprint(w, `event: response.created
data: {"type":"response.created","response":{"id":"resp_tool"}}

event: response.output_item.done
data: {"type":"response.output_item.done","item":{"type":"function_call","id":"fc_test","call_id":"call_test","name":"exec_command","arguments":"{\"cmd\":\"`+command+`\"}"}}

event: response.completed
data: {"type":"response.completed","response":{"id":"resp_tool","object":"response","status":"completed"}}

`)
}
