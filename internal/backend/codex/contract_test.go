//go:build contract

package codex

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/compact"
	"github.com/yaad-index/personal-agent-orchestrator/internal/control"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mirror"
	"github.com/yaad-index/personal-agent-orchestrator/internal/tmux"
)

// Exercise the interactive CLI and real paste path with synthetic credentials,
// a local Responses endpoint and an empty authenticated MCP server.
func TestContract(t *testing.T) {
	for _, bin := range []string{"codex", "tmux"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip(bin + " not installed")
		}
	}
	var connected atomic.Bool
	srv := mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "1"}, nil)
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/mcp" && r.Header.Get("Authorization") == "Bearer fixture-agent" {
			connected.Store(true)
			handler.ServeHTTP(w, r)
			return
		}
		if r.URL.Path != "/v1/responses" || r.Header.Get("Authorization") != "Bearer fixture-provider" {
			w.WriteHeader(403)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, `event: response.created
data: {"type":"response.created","response":{"id":"resp_1"}}

event: response.output_item.done
data: {"type":"response.output_item.done","item":{"type":"message","id":"msg_1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"pong","annotations":[]}]},"output_index":0}

event: response.completed
data: {"type":"response.completed","response":{"id":"resp_1","object":"response","status":"completed","usage":{"input_tokens":42,"output_tokens":3,"total_tokens":45}}}

`)
	}))
	defer server.Close()
	a := Adapter{endpoint: server.URL + "/v1"}
	home := t.TempDir()
	p, l := fixture(t, home)
	t.Setenv("HOME", home)
	socket := fmt.Sprintf("pao-codex-%d", os.Getpid())
	driver := tmux.New(tmux.WithSocket(socket))
	defer func() { _ = exec.Command("tmux", "-L", socket, "kill-server").Run() }()
	plane := control.New(driver, control.WithReady(a.Ready), control.WithCommand(func(p core.Profile) (string, []string, error) {
		s, err := a.Command(p, l)
		return s.Command, append(s.Env, "OPENAI_API_KEY=fixture-provider", "PAO_AGENT_TOKEN=fixture-agent", "PAO_MCP_URL="+server.URL+"/mcp"), err
	}))
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	defer func() {
		if t.Failed() {
			pane, _ := driver.Capture(context.Background(), p.Name)
			t.Log(pane)
		}
	}()
	// The only hook in the synthetic home is the test's inert command.
	// Exercise the real readiness check while a test operator reviews the
	// isolated fixture hook, before delivery is possible.
	started := make(chan error, 1)
	go func() { started <- plane.Launch(ctx, p) }()
	require.Eventually(t, func() bool {
		pane, _ := driver.Capture(ctx, p.Name)
		return strings.Contains(pane, "Hooks need review")
	}, 6*time.Second, 50*time.Millisecond)
	require.False(t, a.Ready(p))
	pane, err := driver.Capture(ctx, p.Name)
	require.NoError(t, err)
	require.Contains(t, pane, "1 hook is new or changed")
	require.Contains(t, pane, "2. Trust all and continue")
	require.NoError(t, driver.SendKeys(ctx, p.Name, "Down", "Enter"))
	require.NoError(t, <-started)
	require.Eventually(t, func() bool {
		pane, _ := driver.Capture(ctx, p.Name)
		return strings.Contains(pane, "for shortcuts") && connected.Load()
	}, 8*time.Second, 100*time.Millisecond)
	require.NoError(t, plane.Deliver(ctx, p, core.Message{Text: "ping"}))
	require.Eventually(t, func() bool {
		r, ok, err := compact.Last(p.Transcript.Path, Reader{})
		return err == nil && ok && r.TurnEnded && r.Tokens == 45
	}, 10*time.Second, 100*time.Millisecond)
	require.True(t, connected.Load())
	entries, err := mirror.Replay(p.Transcript.Path, Reader{})
	require.NoError(t, err)
	require.Len(t, entries, 2)
	require.Equal(t, "ping", entries[0].Text)
	require.Equal(t, "pong", entries[1].Text)
	require.True(t, a.Ready(p))
	require.NoError(t, plane.Kill(ctx, p))
	// An unchanged hook retains the operator's decision on a second launch.

	require.NoError(t, plane.Launch(ctx, p))
	require.True(t, a.Ready(p))
	require.NoError(t, plane.Deliver(ctx, p, core.Message{Text: "second"}))
	require.Eventually(t, func() bool {
		entries, err := mirror.Replay(p.Transcript.Path, Reader{})
		return err == nil && len(entries) == 2 && entries[0].Text == "second" && entries[1].Text == "pong"
	}, 10*time.Second, 100*time.Millisecond)
	require.NoError(t, plane.Kill(ctx, p))
}
