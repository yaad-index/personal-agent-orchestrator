package upstream

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

// perAgentUpstream is a per-agent server: a stateful MCP server of its own for
// each agent the AgentHeader names, as a browser per agent would be, and a
// retirement endpoint that drops one.
type perAgentUpstream struct {
	url string
	// retireStatus is what a retirement is answered with; zero is 204.
	retireStatus atomic.Int32

	mu       sync.Mutex
	servers  map[string]*mcp.Server
	inits    map[string]int
	headers  []string // the AgentHeader of every MCP request, in order
	retired  []string
	unauthed int
}

func newPerAgentUpstream(t *testing.T, token string) *perAgentUpstream {
	t.Helper()
	f := &perAgentUpstream{servers: map[string]*mcp.Server{}, inits: map[string]int{}}
	server := func(r *http.Request) *mcp.Server {
		agent := r.Header.Get(AgentHeader)
		f.mu.Lock()
		defer f.mu.Unlock()
		if s, ok := f.servers[agent]; ok {
			return s
		}
		s := mcp.NewServer(&mcp.Implementation{Name: "per-agent", Version: "1"}, &mcp.ServerOptions{
			InitializedHandler: func(context.Context, *mcp.InitializedRequest) {
				f.mu.Lock()
				f.inits[agent]++
				f.mu.Unlock()
			},
		})
		mcp.AddTool(s, &mcp.Tool{Name: "whoami"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: agent}}}, nil, nil
		})
		f.servers[agent] = s
		return s
	}
	h := mcp.NewStreamableHTTPHandler(server, &mcp.StreamableHTTPOptions{JSONResponse: true})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		if r.Header.Get("Authorization") != "Bearer "+token {
			f.unauthed++
			f.mu.Unlock()
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodDelete && r.Header.Get(RetireHeader) == "1" {
			f.retired = append(f.retired, r.Header.Get(AgentHeader))
			_, known := f.servers[r.Header.Get(AgentHeader)]
			delete(f.servers, r.Header.Get(AgentHeader))
			f.mu.Unlock()
			switch st := int(f.retireStatus.Load()); {
			case st != 0:
				w.WriteHeader(st)
			case !known:
				w.WriteHeader(http.StatusNotFound)
			default:
				w.WriteHeader(http.StatusNoContent)
			}
			return
		}
		f.headers = append(f.headers, r.Header.Get(AgentHeader))
		f.mu.Unlock()
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	f.url = ts.URL
	return f
}

func (f *perAgentUpstream) seen() (headers, retired []string, inits map[string]int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.headers...), append([]string{}, f.retired...), map[string]int{"a": f.inits["handle-a"], "b": f.inits["handle-b"]}
}

func perAgentConf(url string) config.MCPUpstream {
	return config.MCPUpstream{Name: "browser", URL: url, PerAgent: true, Tools: map[string]config.UpstreamTool{"whoami": {}}}
}

func whoami(t *testing.T, s *Server, handle string) string {
	t.Helper()
	res, err := s.Call(withHandle(context.Background(), handle), "whoami", nil)
	require.NoError(t, err)
	require.Len(t, res.Content, 1)
	return res.Content[0].(*mcp.TextContent).Text
}

func TestEachAgentHasASessionOfItsOwnThatNamesItOnEveryRequest(t *testing.T) {
	f := newPerAgentUpstream(t, "tok")
	s := New(perAgentConf(f.url), func() (string, error) { return "tok", nil })
	defer func() { _ = s.Close() }()

	assert.Equal(t, "handle-a", whoami(t, s, "handle-a"))
	assert.Equal(t, "handle-b", whoami(t, s, "handle-b"))
	assert.Equal(t, "handle-a", whoami(t, s, "handle-a"), "a's session is a's again, not b's")

	headers, _, inits := f.seen()
	assert.Equal(t, map[string]int{"a": 1, "b": 1}, inits, "one session per agent, kept and reused")
	assert.NotContains(t, headers, "", "no request of a per-agent session goes without the agent")
}

func TestAPerAgentServerIsNotUsedForNoAgent(t *testing.T) {
	f := newPerAgentUpstream(t, "tok")
	s := New(perAgentConf(f.url), func() (string, error) { return "tok", nil })

	_, err := s.Call(context.Background(), "whoami", nil)
	assert.ErrorIs(t, err, ErrNoAgent)
	_, _, err = s.Tools(context.Background())
	assert.ErrorIs(t, err, ErrNoAgent)
	headers, _, _ := f.seen()
	assert.Empty(t, headers, "nothing reached the server")
}

func TestAServerThatIsNotPerAgentIsNeverToldAnAgent(t *testing.T) {
	f := newPerAgentUpstream(t, "tok")
	c := perAgentConf(f.url)
	c.PerAgent = false
	s := New(c, func() (string, error) { return "tok", nil })
	defer func() { _ = s.Close() }()

	assert.Equal(t, "", whoami(t, s, "handle-a"), "a handle in reach is not sent to a shared server")
	require.NoError(t, s.Retire(context.Background(), "handle-a"))
	_, retired, _ := f.seen()
	assert.Empty(t, retired, "nor is it asked to retire one")
}

func TestForgettingAnAgentEndsItsSessionAndKeepsItsState(t *testing.T) {
	f := newPerAgentUpstream(t, "tok")
	s := New(perAgentConf(f.url), func() (string, error) { return "tok", nil })
	defer func() { _ = s.Close() }()

	whoami(t, s, "handle-a")
	whoami(t, s, "handle-b")
	s.Forget("handle-a")
	whoami(t, s, "handle-a")
	whoami(t, s, "handle-b")

	_, retired, inits := f.seen()
	assert.Equal(t, map[string]int{"a": 2, "b": 1}, inits, "a connected again; b's session was untouched")
	assert.Empty(t, retired, "a stop is not a removal")
}

func TestRetiringAnAgentAsksTheServerToDropItWithTheCredential(t *testing.T) {
	f := newPerAgentUpstream(t, "tok")
	s := New(perAgentConf(f.url), func() (string, error) { return "tok", nil })
	defer func() { _ = s.Close() }()

	whoami(t, s, "handle-a")
	require.NoError(t, s.Retire(context.Background(), "handle-a"))
	require.NoError(t, s.Retire(context.Background(), "handle-never-used"), "a server that keeps nothing for it has nothing to drop")

	_, retired, _ := f.seen()
	assert.Equal(t, []string{"handle-a", "handle-never-used"}, retired)
	f.mu.Lock()
	assert.Zero(t, f.unauthed, "every request carried the credential")
	f.mu.Unlock()
}

func TestARetirementTheServerDoesNotConfirmIsAnError(t *testing.T) {
	f := newPerAgentUpstream(t, "tok")
	f.retireStatus.Store(http.StatusInternalServerError)
	s := New(perAgentConf(f.url), func() (string, error) { return "tok", nil })

	err := s.Retire(context.Background(), "handle-a")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "500")

	bad := New(perAgentConf(f.url), func() (string, error) { return "wrong", nil })
	f.retireStatus.Store(0)
	assert.Error(t, bad.Retire(context.Background(), "handle-a"), "refused for a wrong credential is not dropped")
}

func TestACatalogTellsAPerAgentServerTheHandleOfTheAgentPaoActsFor(t *testing.T) {
	f := newPerAgentUpstream(t, "tok")
	c := NewCatalog(New(perAgentConf(f.url), func() (string, error) { return "tok", nil }))
	defer func() { _ = c.Close() }()
	c.Handles = func(agent string) (string, error) { return "handle-" + agent, nil }

	assert.Empty(t, c.Tools(context.Background()), "for no agent a per-agent server is not listed")
	tools := c.Tools(WithAgent(context.Background(), "a"))
	require.Len(t, tools, 1, "it is listed through the first agent that asks, at once, not after a retry interval")
	assert.Equal(t, "browser__whoami", tools[0].Name)

	res, err := c.Call(WithAgent(context.Background(), "b"), "browser__whoami", nil)
	require.NoError(t, err)
	assert.Equal(t, "handle-b", res.Content[0].(*mcp.TextContent).Text)

	_, err = c.Call(context.Background(), "browser__whoami", nil)
	assert.ErrorIs(t, err, ErrNoAgent, "the operator, no agent, has no session there")

	require.NoError(t, c.Retire(context.Background(), "handle-b"))
	_, retired, _ := f.seen()
	assert.Equal(t, []string{"handle-b"}, retired)
}

func TestAnAgentWithNoHandleIsRefusedNotSentWithout(t *testing.T) {
	f := newPerAgentUpstream(t, "tok")
	c := NewCatalog(New(perAgentConf(f.url), func() (string, error) { return "tok", nil }))
	c.Handles = func(string) (string, error) { return "", assert.AnError }

	_, err := c.Call(WithAgent(context.Background(), "a"), "browser__whoami", nil)
	assert.ErrorIs(t, err, assert.AnError)
	headers, _, _ := f.seen()
	assert.Empty(t, headers)
}
