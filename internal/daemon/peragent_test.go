package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/upstream"
)

// perAgentServer is a per-agent upstream: a stateful MCP server of its own for
// each agent the agent header names, whose one tool says which agent it is
// for, and the retirement of one.
type perAgentServer struct {
	url string

	mu      sync.Mutex
	servers map[string]*mcp.Server
	retired []string
}

func newPerAgentServer(t *testing.T, token string) *perAgentServer {
	t.Helper()
	f := &perAgentServer{servers: map[string]*mcp.Server{}}
	h := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		agent := r.Header.Get(upstream.AgentHeader)
		f.mu.Lock()
		defer f.mu.Unlock()
		if s, ok := f.servers[agent]; ok {
			return s
		}
		s := mcp.NewServer(&mcp.Implementation{Name: "browser", Version: "1"}, nil)
		mcp.AddTool(s, &mcp.Tool{Name: "whoami"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: agent}}}, nil, nil
		})
		f.servers[agent] = s
		return s
	}, &mcp.StreamableHTTPOptions{JSONResponse: true})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodDelete && r.Header.Get(upstream.RetireHeader) == "1" {
			f.mu.Lock()
			f.retired = append(f.retired, r.Header.Get(upstream.AgentHeader))
			f.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	f.url = ts.URL
	return f
}

func (f *perAgentServer) retirements() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.retired...)
}

func whoamiAs(t *testing.T, cs *mcp.ClientSession) string {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "browser__whoami", Arguments: map[string]any{}})
	require.NoError(t, err)
	require.False(t, res.IsError, "%+v", res.Content)
	return res.Content[0].(*mcp.TextContent).Text
}

func TestEachAgentReachesAPerAgentUpstreamAsItselfAndAnAgentRemovedWhilePaoWasDownIsRetired(t *testing.T) {
	f := newPerAgentServer(t, "upstream-secret")
	t.Setenv(upstreamCredEnv, "upstream-secret")
	var handles string
	n := startNodeWith(t, map[string]string{"boss": "", "other": ""}, func(_, _ string, cfg *config.Config) {
		cfg.Orchestrator.MCPUpstreams = []config.MCPUpstream{{
			Name: "browser", URL: f.url, CredentialEnv: upstreamCredEnv, PerAgent: true,
			Tools: map[string]config.UpstreamTool{"whoami": {Tags: []string{"browsing"}, Risk: gate.RiskRead}},
		}}
		cfg.Orchestrator.Tags = map[string]config.Bundle{"browsing": {Tools: []string{"browser__whoami"}}}
		for i := range cfg.Profiles {
			cfg.Profiles[i].Tags = append(cfg.Profiles[i].Tags, "browsing")
		}
		// an agent that had a handle, and was removed while pao was not running,
		// and one the node still has, from its last run
		require.NoError(t, os.MkdirAll(cfg.Orchestrator.StateDir, 0o700))
		handles = filepath.Join(cfg.Orchestrator.StateDir, "agent-handles.json")
		require.NoError(t, os.WriteFile(handles, []byte(`{"agents":{"ghost":"ghost-0123456789abcdef","boss":"boss-00000000000000aa"},"retiring":{}}`), 0o600))
	})
	ctx := context.Background()
	for _, a := range []string{"boss", "other"} {
		_, err := n.client.Post(ctx, "human", "wake up", "name", a)
		require.NoError(t, err)
		_ = n.next(t)
	}

	boss := mcpSession(t, n, agentToken(t, n, "boss"))
	other := mcpSession(t, n, agentToken(t, n, "other"))
	b, o := whoamiAs(t, boss), whoamiAs(t, other)
	assert.Equal(t, "boss-00000000000000aa", b, "the handle it had before the restart")
	assert.True(t, strings.HasPrefix(o, "other-"), o)
	assert.Equal(t, b, whoamiAs(t, boss), "the same agent reaches the same session")

	require.Eventually(t, func() bool { return len(f.retirements()) == 1 }, 10*time.Second, 20*time.Millisecond)
	assert.Equal(t, []string{"ghost-0123456789abcdef"}, f.retirements(), "only the agent the node no longer has")
	require.Eventually(t, func() bool {
		data, err := os.ReadFile(handles)
		if err != nil {
			return false
		}
		var st struct {
			Agents   map[string]string `json:"agents"`
			Retiring map[string]string `json:"retiring"`
		}
		return json.Unmarshal(data, &st) == nil && len(st.Retiring) == 0 && st.Agents["boss"] == b && st.Agents["ghost"] == ""
	}, 10*time.Second, 20*time.Millisecond, "the ghost's handle is forgotten once dropped, the living agents' kept")

}
