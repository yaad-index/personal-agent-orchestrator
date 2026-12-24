//go:build linux && contract && spike

package codex

import (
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
	handler := (&gate.Server{Gate: &gate.Gate{Policy: policy}, Agents: contractAgents}).Handler()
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
	require.NoError(t, os.WriteFile(path, fixtureGate().policy(), 0600))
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
