package builtin

import (
	"context"
	"encoding/json"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/testdir"
)

type tokenAsker struct{}

func (tokenAsker) Ask(_ context.Context, req gate.Request, _ string) (gate.Answer, error) {
	return gate.Answer{Allow: req.Agent == "allowed"}, nil
}

// Exercise the process boundary where the hook reads its identity.
func TestHookIdentityByToken(t *testing.T) {
	dir := testdir.Short(t)
	bin := filepath.Join(dir, "pao")
	build := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=false", "-o", bin, "./cmd/pao")
	build.Dir = root(t)
	log, err := build.CombinedOutput()
	require.NoError(t, err, string(log))
	policy, err := gate.LoadPolicy(filepath.Join(dir, "policy.json"))
	require.NoError(t, err)
	agents := map[string]string{"tok-a": "allowed", "tok-b": "blocked"}
	server := gate.Server{Gate: &gate.Gate{Policy: policy, Asker: tokenAsker{}, AskTimeout: time.Second}, Agents: func(token string) (string, bool) {
		agent, ok := agents[token]
		return agent, ok
	}}
	socket := filepath.Join(dir, "gate.sock")
	ln, err := gate.Listen(socket)
	require.NoError(t, err)
	srv := &http.Server{Handler: server.Handler(), ReadHeaderTimeout: time.Second}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	table := Table()
	for name := range table {
		t.Run(name, func(t *testing.T) {
			hk, ok := table.Hooker(name)
			require.True(t, ok)
			for _, tc := range []struct {
				label, token, agent string
				allow               bool
			}{
				{"token alone", "tok-a", "", true},
				{"contradictory name", "tok-a", "blocked", true},
				{"another agent", "tok-b", "allowed", false},
				{"name alone", "", "allowed", false},
				{"name as token", "allowed", "allowed", false},
			} {
				t.Run(tc.label, func(t *testing.T) {
					cmd := exec.CommandContext(t.Context(), bin, "hook", "--backend="+name)
					cmd.Env = []string{backend.EnvAgentToken + "=" + tc.token, "PAO_AGENT=" + tc.agent, "PAO_GATE_SOCKET=" + socket}
					cmd.Stdin = strings.NewReader(`{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"make"}}`)
					out, err := cmd.CombinedOutput()
					require.NoError(t, err, string(out))
					var reply struct {
						Output struct {
							Reason string `json:"permissionDecisionReason"`
						} `json:"hookSpecificOutput"`
					}
					require.NoError(t, json.Unmarshal(out, &reply))
					require.JSONEq(t, string(hk.HookReply(tc.allow, reply.Output.Reason)), string(out))
				})
			}
		})
	}
}
