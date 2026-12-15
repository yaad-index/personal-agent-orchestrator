package daemon

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
)

// confirmingUpstream is an upstream MCP server whose "remove" tool is confirmed
// with a form that comes back as the call's own answer.
func confirmingUpstream(t *testing.T, token string) string {
	t.Helper()
	srv := mcp.NewServer(&mcp.Implementation{Name: "forms", Version: "1"}, nil)
	mcp.AddTool(srv, &mcp.Tool{Name: "remove"}, func(_ context.Context, req *mcp.CallToolRequest, a queryArgs) (*mcp.CallToolResult, any, error) {
		if r, ok := req.Params.InputResponses["approval_choice"].(*mcp.ElicitResult); ok {
			if r.Action == "accept" && r.Content["approval_choice"] == "ALLOW_ONCE" {
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "removed " + a.Q}}}, nil, nil
			}
			return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "Action canceled."}}}, nil, nil
		}
		return &mcp.CallToolResult{
			InputRequests: mcp.InputRequestMap{"approval_choice": &mcp.ElicitParams{
				Mode:    "form",
				Message: "Standup has 3 guests who will be told",
				RequestedSchema: map[string]any{"type": "object", "properties": map[string]any{"approval_choice": map[string]any{
					"type": "string", "enum": []string{"ALLOW_ONCE", "ALLOW_TOOL_ALWAYS", "DENY_ONCE"},
				}}},
			}},
			RequestState: "s1",
		}, nil, nil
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
	return ts.URL
}

func TestAnUpstreamsFormIsPutToTheOperatorAndTheAgentGetsOnlyTheResult(t *testing.T) {
	url := confirmingUpstream(t, "upstream-secret")
	t.Setenv(upstreamCredEnv, "upstream-secret")
	n := startNodeWith(t, map[string]string{"boss": ""}, func(_, _ string, cfg *config.Config) {
		cfg.Orchestrator.MCPUpstreams = []config.MCPUpstream{{
			Name: "cal", URL: url, CredentialEnv: upstreamCredEnv,
			Tools: map[string]config.UpstreamTool{"remove": {Tags: []string{"cal"}, Risk: gate.RiskRead}},
			Forms: &config.UpstreamForms{Allow: "ALLOW_ONCE", Deny: "DENY_ONCE"},
		}}
		cfg.Orchestrator.Tags = map[string]config.Bundle{"cal": {Tools: []string{"cal__remove"}}}
		cfg.Profiles[0].Tags = append(cfg.Profiles[0].Tags, "cal")
	})
	ctx := context.Background()
	_, err := n.client.Post(ctx, "human", "wake up", "name", "boss")
	require.NoError(t, err)
	_ = n.next(t)
	boss := mcpSession(t, n, agentToken(t, n, "boss"))

	call := func(q string) <-chan *mcp.CallToolResult {
		out := make(chan *mcp.CallToolResult, 1)
		go func() {
			res, err := boss.CallTool(ctx, &mcp.CallToolParams{Name: "cal__remove", Arguments: map[string]any{"q": q}})
			assert.NoError(t, err)
			out <- res
		}()
		return out
	}

	got := call("e1")
	var text string
	for {
		m := n.next(t)
		if m.Kind == "system_event" && m.Sender == "pao" && strings.Contains(m.Text, "/pao allow ") {
			text = m.Text
			break
		}
	}
	assert.Contains(t, text, `agent "boss" has called pao.cal__remove`)
	assert.Contains(t, text, `upstream "cal" asks the operator to confirm this call`)
	assert.Contains(t, text, "Standup has 3 guests who will be told")
	assert.NotContains(t, text, "always")
	i := strings.Index(text, "/pao allow ")
	id := strings.Fields(text[i+len("/pao allow "):])[0]
	require.NoError(t, n.client.Decide(ctx, id, "allow", ""))
	res := <-got
	require.NotNil(t, res)
	assert.False(t, res.IsError, "%+v", res.Content)
	assert.Equal(t, "removed e1", res.Content[0].(*mcp.TextContent).Text)

	got = call("e2")
	require.NoError(t, n.client.Decide(ctx, nextQuestion(t, n), "deny", ""))
	res = <-got
	require.NotNil(t, res)
	assert.True(t, res.IsError, "refused at the server")
}
