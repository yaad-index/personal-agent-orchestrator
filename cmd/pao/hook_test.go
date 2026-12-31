package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend/builtin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/testdir"
)

type answerer struct{ ans gate.Answer }

func (a answerer) Ask(context.Context, gate.Request, string) (gate.Answer, error) { return a.ans, nil }

// tokenAgents is the node's token registry for these tests: "tok-" and the
// agent's name. Any other token is one pao does not know.
func tokenAgents(token string) (string, bool) {
	name, ok := strings.CutPrefix(token, "tok-")
	return name, ok && name != ""
}

func gateSocket(t *testing.T, asker gate.Asker) string {
	t.Helper()
	pol, err := gate.LoadPolicy(filepath.Join(t.TempDir(), "p.json"))
	require.NoError(t, err)
	g := &gate.Gate{Policy: pol, Asker: asker, AutoAllow: gate.DefaultAutoAllow(), AskTimeout: time.Second}
	sock := filepath.Join(testdir.Short(t), "g.sock")
	ln, err := gate.Listen(sock)
	require.NoError(t, err)
	srv := &http.Server{Handler: (&gate.Server{Gate: g, Agents: tokenAgents}).Handler(), ReadHeaderTimeout: time.Second}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return sock
}

// claudeHook is the hook format the payloads below are written in.
func claudeHook(t *testing.T) backend.Hooker {
	t.Helper()
	h, ok := builtin.Table().Hooker("claude-code")
	require.True(t, ok)
	return h
}

type out struct {
	Out struct {
		Decision string `json:"permissionDecision"`
		Reason   string `json:"permissionDecisionReason"`
	} `json:"hookSpecificOutput"`
}

func hook(t *testing.T, stdin, token, socket string) out {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, runHook(context.Background(), claudeHook(t), strings.NewReader(stdin), &buf, token, socket))
	var o out
	require.NoError(t, json.Unmarshal(buf.Bytes(), &o), buf.String())
	return o
}

const bashMake = `{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"make"}}`
const readX = `{"hook_event_name":"PreToolUse","tool_name":"Read","tool_input":{"file_path":"/x"}}`

func TestHookAllowsARead(t *testing.T) {
	o := hook(t, readX, "tok-a", gateSocket(t, nil))
	assert.Equal(t, "allow", o.Out.Decision)
}

func TestHookDeniesWhenTheOperatorDenies(t *testing.T) {
	o := hook(t, bashMake, "tok-a", gateSocket(t, answerer{gate.Answer{Allow: false, Reason: "not now"}}))
	assert.Equal(t, "deny", o.Out.Decision)
	assert.Contains(t, o.Out.Reason, "not now")
	assert.Contains(t, o.Out.Reason, "Do not retry", "the agent is told to stay actionable, not loop")
}

func TestHookAllowsWhenTheOperatorAllows(t *testing.T) {
	o := hook(t, bashMake, "tok-a", gateSocket(t, answerer{gate.Answer{Allow: true}}))
	assert.Equal(t, "allow", o.Out.Decision)
	assert.NotContains(t, o.Out.Reason, "Do not retry")
}

func TestHookFailsClosedWhenNoGateIsConfigured(t *testing.T) {
	for _, tc := range [][2]string{{"", "/s"}, {"tok-a", ""}, {"", ""}} {
		o := hook(t, readX, tc[0], tc[1])
		assert.Equal(t, "deny", o.Out.Decision, "token=%q socket=%q", tc[0], tc[1])
	}
}

func TestHookFailsClosedWhenTheGateIsDown(t *testing.T) {
	o := hook(t, readX, "tok-a", filepath.Join(testdir.Short(t), "absent.sock"))
	assert.Equal(t, "deny", o.Out.Decision, "even a read is denied when the gate cannot be reached")
	assert.Contains(t, o.Out.Reason, "could not be reached")
}

func TestHookFailsClosedOnUnreadableInput(t *testing.T) {
	sock := gateSocket(t, answerer{gate.Answer{Allow: true}})
	for _, in := range []string{``, `{`, `{"hook_event_name":"PreToolUse"}`, `{"hook_event_name":"PostToolUse","tool_name":"Read","tool_input":{}}`} {
		o := hook(t, in, "tok-a", sock)
		assert.Equal(t, "deny", o.Out.Decision, "input %q", in)
	}
}

// stuckAsker never answers until its context ends.
type stuckAsker struct{}

func (stuckAsker) Ask(ctx context.Context, _ gate.Request, _ string) (gate.Answer, error) {
	<-ctx.Done()
	return gate.Answer{}, ctx.Err()
}

func TestAHookDeniesBeforeTheBackendGivesUpOnIt(t *testing.T) {
	// The gate here waits a second for an operator who never answers; the
	// hook's own deadline is shorter, and it denies when it passes, since a
	// backend that gives up on its hook lets the call through.
	sock := gateSocket(t, stuckAsker{})
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	var buf bytes.Buffer
	start := time.Now()
	require.NoError(t, runHook(ctx, claudeHook(t), strings.NewReader(bashMake), &buf, "tok-a", sock))
	assert.Less(t, time.Since(start), 900*time.Millisecond, "it did not wait for the gate")
	var o out
	require.NoError(t, json.Unmarshal(buf.Bytes(), &o), buf.String())
	assert.Equal(t, "deny", o.Out.Decision)
	assert.Contains(t, o.Out.Reason, "did not answer in time")
}

func TestAHookForABackendWithoutOneFailsAndSoBlocksTheCall(t *testing.T) {
	err := HookCmd{Backend: "absent"}.Run()
	require.Error(t, err, "a failing hook exits 2 in its wrapper, which blocks the call")
	assert.Contains(t, err.Error(), `no backend "absent" with a hook`)
}

// Both native formats currently use the same Bash envelope. Keep the
// operator decision scoped to the caller even on the same gate socket.
type scopedAnswerer struct{}

func (scopedAnswerer) Ask(_ context.Context, req gate.Request, _ string) (gate.Answer, error) {
	return gate.Answer{Allow: req.Agent == "allowed"}, nil
}

func TestRuntimeConformanceGate(t *testing.T) {
	sock := gateSocket(t, scopedAnswerer{})
	down := filepath.Join(testdir.Short(t), "absent.sock")
	for name := range builtin.Table() {
		t.Run(name, func(t *testing.T) {
			hk, ok := builtin.Table().Hooker(name)
			require.True(t, ok)
			// The agent is the one its token belongs to; a token pao does
			// not know is denied, whatever name the environment holds.
			for _, tc := range []struct{ token, socket, want string }{
				{"tok-allowed", sock, "allow"},
				{"tok-blocked", sock, "deny"},
				{"tok-allowed", down, "deny"},
				{"allowed", sock, "deny"},
			} {
				var buf bytes.Buffer
				require.NoError(t, runHook(t.Context(), hk, strings.NewReader(bashMake), &buf, tc.token, tc.socket))
				if name == "codex" && tc.want == "allow" {
					// Native PreToolUse continues with the original input on an empty object.
					require.JSONEq(t, "{}", buf.String())
					continue
				}
				var reply out
				require.NoError(t, json.Unmarshal(buf.Bytes(), &reply))
				require.Equal(t, tc.want, reply.Out.Decision, tc.token)
			}
		})
	}
}

// TestTheHookIsTheAgentItsTokenSaysWhateverNameItIsGiven pins the hook as the
// backend runs it, from the agent's environment: it asks with the token in
// PAO_AGENT_TOKEN, and a name in PAO_AGENT changes nothing.
func TestTheHookIsTheAgentItsTokenSaysWhateverNameItIsGiven(t *testing.T) {
	sock := gateSocket(t, scopedAnswerer{})
	run := func(token, name string) string {
		t.Helper()
		t.Setenv(backend.EnvAgentToken, token)
		t.Setenv("PAO_AGENT", name)
		t.Setenv(envGateSocket, sock)
		in, err := os.CreateTemp(t.TempDir(), "in")
		require.NoError(t, err)
		_, err = in.WriteString(bashMake)
		require.NoError(t, err)
		_, err = in.Seek(0, 0)
		require.NoError(t, err)
		outFile, err := os.CreateTemp(t.TempDir(), "out")
		require.NoError(t, err)
		stdin, stdout := os.Stdin, os.Stdout
		os.Stdin, os.Stdout = in, outFile
		err = HookCmd{Backend: "claude-code"}.Run()
		os.Stdin, os.Stdout = stdin, stdout
		require.NoError(t, err)
		b, err := os.ReadFile(outFile.Name())
		require.NoError(t, err)
		var o out
		require.NoError(t, json.Unmarshal(b, &o), string(b))
		return o.Out.Decision
	}
	assert.Equal(t, "allow", run("tok-allowed", "blocked"), "the token's agent, not the name")
	assert.Equal(t, "deny", run("tok-blocked", "allowed"), "a name does not make it another agent")
	assert.Equal(t, "deny", run("", "allowed"), "with no token there is no one to ask for")
}
