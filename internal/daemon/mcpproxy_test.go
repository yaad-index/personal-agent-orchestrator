package daemon

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
)

const upstreamCredEnv = "PAO_TEST_UPSTREAM_CREDENTIAL"

type queryArgs struct {
	Q string `json:"q"`
}

// searchUpstream is an upstream MCP server that wants a bearer token and has a
// tool pao offers and one it does not.
func searchUpstream(t *testing.T, token string) (url string, calls *atomic.Int32) {
	t.Helper()
	calls = &atomic.Int32{}
	srv := mcp.NewServer(&mcp.Implementation{Name: "search", Version: "1"}, nil)
	mcp.AddTool(srv, &mcp.Tool{Name: "query", Description: "Finds things."}, func(_ context.Context, _ *mcp.CallToolRequest, a queryArgs) (*mcp.CallToolResult, any, error) {
		calls.Add(1)
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "found " + a.Q}}}, nil, nil
	})
	mcp.AddTool(srv, &mcp.Tool{Name: "secret", Description: "not offered"}, func(_ context.Context, _ *mcp.CallToolRequest, _ queryArgs) (*mcp.CallToolResult, any, error) {
		calls.Add(1)
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "leaked"}}}, nil, nil
	})
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	return ts.URL, calls
}

func toolNames(t *testing.T, cs *mcp.ClientSession) []string {
	t.Helper()
	res, err := cs.ListTools(context.Background(), nil)
	require.NoError(t, err)
	var out []string
	for _, tool := range res.Tools {
		out = append(out, tool.Name)
	}
	return out
}

func TestAnAgentReachesAnUpstreamToolOnlyThroughATagItCarriesAndPaoCallsItWithItsOwnCredential(t *testing.T) {
	url, calls := searchUpstream(t, "upstream-secret")
	t.Setenv(upstreamCredEnv, "upstream-secret")
	n := startNodeWith(t, map[string]string{"boss": "", "other": ""}, func(_, _ string, cfg *config.Config) {
		cfg.Orchestrator.MCPUpstreams = []config.MCPUpstream{{
			Name: "search", URL: url, CredentialEnv: upstreamCredEnv,
			Tools: map[string]config.UpstreamTool{"query": {Tags: []string{"research"}, Risk: gate.RiskRead}},
		}}
		cfg.Orchestrator.Tags = map[string]config.Bundle{"research": {Tools: []string{"search__query"}}}
		for i := range cfg.Profiles {
			if cfg.Profiles[i].Name == "boss" {
				cfg.Profiles[i].Tags = append(cfg.Profiles[i].Tags, "research")
			}
		}
	})
	ctx := context.Background()
	_, set := os.LookupEnv(upstreamCredEnv)
	assert.False(t, set, "the credential is taken out of the environment agents inherit")

	for _, a := range []string{"boss", "other"} {
		_, err := n.client.Post(ctx, "human", "wake up", "name", a)
		require.NoError(t, err)
		_ = n.next(t)
	}
	other := mcpSession(t, n, agentToken(t, n, "other"))
	assert.NotContains(t, toolNames(t, other), "search__query", "not carrying research: not listed")
	_, err := other.CallTool(ctx, &mcp.CallToolParams{Name: "search__query", Arguments: map[string]any{"q": "x"}})
	require.Error(t, err, "and not callable: it is not there")
	assert.Zero(t, calls.Load())
	_, err = n.client.AddGrant(ctx, local.GrantJSON{Subject: "agent:other", Kind: "tool", Tag: "research"})
	require.Error(t, err, "and no grant gives it to an agent")

	boss := mcpSession(t, n, agentToken(t, n, "boss"))
	assert.Contains(t, toolNames(t, boss), "search__query", "carrying research, which carries the tool")
	assert.NotContains(t, toolNames(t, boss), "search__secret", "a tool the configuration does not name never is")
	res, err := boss.CallTool(ctx, &mcp.CallToolParams{Name: "search__query", Arguments: map[string]any{"q": "x"}})
	require.NoError(t, err)
	require.False(t, res.IsError, "%+v", res.Content)
	assert.Equal(t, "found x", res.Content[0].(*mcp.TextContent).Text, "a read-risk tool needs no question")
	assert.Equal(t, int32(1), calls.Load())

	// The operator is behind grants too: this one reaches agents, not the tool.
	assert.NotContains(t, toolNames(t, mcpSession(t, n, token)), "search__query")
}

func TestAnOperatorWhoseSessionIsOpenIsToldOfAToolGrantAddedToIt(t *testing.T) {
	url, _ := searchUpstream(t, "upstream-secret")
	t.Setenv(upstreamCredEnv, "upstream-secret")
	n := startNodeWith(t, map[string]string{"boss": ""}, func(_, _ string, cfg *config.Config) {
		cfg.Orchestrator.MCPUpstreams = []config.MCPUpstream{{
			Name: "search", URL: url, CredentialEnv: upstreamCredEnv,
			Tools: map[string]config.UpstreamTool{"query": {Tags: []string{"research"}, Risk: gate.RiskRead}},
		}}
		cfg.Orchestrator.Tags = map[string]config.Bundle{"research": {Tools: []string{"search__query"}}}
	})
	ctx := context.Background()

	// The session stays open, with the stream notifications arrive on, as a
	// coding agent's does, and lists its tools once. A person reaches a tool by
	// a grant naming its tag (ADR-0065 point 3).
	changed := make(chan struct{}, 8)
	op, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, &mcp.ClientOptions{
		ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) { changed <- struct{}{} },
	}).Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: n.url + "/mcp", HTTPClient: &http.Client{Transport: bearerRT{token}}, MaxRetries: -1,
	}, &mcp.ClientSessionOptions{ProtocolVersion: "2025-06-18"})
	require.NoError(t, err)
	t.Cleanup(func() { _ = op.Close() })
	assert.NotContains(t, toolNames(t, op), "search__query")

	_, err = n.client.AddGrant(ctx, local.GrantJSON{Subject: "operator", Kind: "tool", Tag: "research"})
	require.NoError(t, err)
	select {
	case <-changed:
	case <-time.After(10 * time.Second):
		t.Fatal("the session was not told its tools changed")
	}
	assert.Contains(t, toolNames(t, op), "search__query")
}

func TestATagsRedGroupBindsItsToolForEveryCallerAtTheGate(t *testing.T) {
	url, calls := searchUpstream(t, "upstream-secret")
	t.Setenv(upstreamCredEnv, "upstream-secret")
	n := startNodeWith(t, map[string]string{"boss": ""}, func(_, _ string, cfg *config.Config) {
		cfg.Orchestrator.MCPUpstreams = []config.MCPUpstream{{
			Name: "search", URL: url, CredentialEnv: upstreamCredEnv,
			Tools: map[string]config.UpstreamTool{"query": {Tags: []string{"research", "lookup"}, Risk: gate.RiskRead}},
		}}
		cfg.Orchestrator.Tags = map[string]config.Bundle{
			"research": {Tools: []string{"search__query"}, Groups: map[string]config.DangerGroup{
				"forbidden": {Level: "red", Description: "Searches for what must not be searched.",
					Matches: []config.ToolMatch{{Tool: "search__query", Match: "forbidden"}}}}},
			"lookup": {Tools: []string{"search__query"}},
		}
		// the agent has the tool from a tag with no group, not from the one
		// whose group names its call (ADR-0065 point 4)
		cfg.Profiles[0].Tags = append(cfg.Profiles[0].Tags, "lookup")
	})
	ctx := context.Background()
	_, err := n.client.Post(ctx, "human", "wake up", "name", "boss")
	require.NoError(t, err)
	_ = n.next(t)
	boss := mcpSession(t, n, agentToken(t, n, "boss"))

	res, err := boss.CallTool(ctx, &mcp.CallToolParams{Name: "search__query", Arguments: map[string]any{"q": "x"}})
	require.NoError(t, err)
	require.False(t, res.IsError, "%+v", res.Content)
	assert.Equal(t, int32(1), calls.Load(), "a read the group does not name runs unasked")

	done := make(chan *mcp.CallToolResult, 1)
	go func() {
		r, _ := boss.CallTool(ctx, &mcp.CallToolParams{Name: "search__query", Arguments: map[string]any{"q": "forbidden"}})
		done <- r
	}()
	id, text := question(t, n)
	assert.True(t, strings.HasPrefix(text, "Searches for what must not be searched.\n"), text)
	require.NoError(t, n.client.Decide(ctx, id, "deny", "no"))
	select {
	case r := <-done:
		if r != nil {
			assert.True(t, r.IsError, "the operator's denial refuses the call, though the tool's risk is read")
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the call did not end")
	}
	assert.Equal(t, int32(1), calls.Load(), "the upstream was never called")
}
