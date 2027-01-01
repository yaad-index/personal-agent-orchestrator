package daemon

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/agenthandle"
	"github.com/yaad-index/personal-agent-orchestrator/internal/agentops"
	"github.com/yaad-index/personal-agent-orchestrator/internal/chatapi"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/reach"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/upstream"
)

// routeTag lets the operator address the agents carrying tag, and nothing else.
type routeTag string

func (o routeTag) Allow(s access.Subject, a access.Action, r access.Resource) bool {
	if s.Kind != access.KindOperator || a != access.Route {
		return false
	}
	for _, t := range r.Tags {
		if t == string(o) {
			return true
		}
	}
	return false
}

// browserServer gives a link to the view of any handle it is asked for, except
// "gone", which it keeps nothing for; asked records the handles.
func browserServer(t *testing.T) (string, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var asked []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := r.Header.Get(upstream.AgentHeader)
		mu.Lock()
		asked = append(asked, h)
		mu.Unlock()
		if r.URL.Path != "/view" || r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusTeapot)
			return
		}
		_, _ = io.WriteString(w, `{"url":"http://view.example:6080/v/`+h+`/","expires":1900000000}`)
	}))
	t.Cleanup(ts.Close)
	return ts.URL + "/mcp", func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), asked...)
	}
}

func TestTheBrowserCommandGivesALinkOnlyForAnAgentTheOperatorMayAddressWithABrowser(t *testing.T) {
	url, asked := browserServer(t)
	handles, err := agenthandle.Load(filepath.Join(t.TempDir(), "agent-handles.json"))
	require.NoError(t, err)
	vault, err := handles.Handle("vault")
	require.NoError(t, err)
	_, err = handles.Handle("other")
	require.NoError(t, err)
	_, err = handles.Handle("remote")
	require.NoError(t, err)
	tok := func() (string, error) { return "tok", nil }
	cat := upstream.NewCatalog(upstream.New(config.MCPUpstream{Name: "browser", URL: url, PerAgent: true, View: true,
		Tools: map[string]config.UpstreamTool{"q": {}}}, tok))
	profiles := map[string]core.Profile{
		"vault": {Name: "vault", Tags: []string{"home"}},
		"fresh": {Name: "fresh", Tags: []string{"home"}},
		"other": {Name: "other", Tags: []string{"elsewhere"}},
	}
	c := chatapi.Features{AgentFeature: agentops.Service{Views: browserViews{handles: handles, upstreams: cat},
		Reach: reach.Agents{Auth: routeTag("home"), Lookup: func(n string) (core.Profile, core.State, bool) {
			p, ok := profiles[n]
			return p, core.Running, ok
		}}}}

	l, err := c.BrowserLink(context.Background(), chatapi.By{Operator: true}, "vault")
	require.NoError(t, err)
	assert.Equal(t, "http://view.example:6080/v/"+vault+"/", l.URL, "asked by the agent's own handle")
	assert.Equal(t, time.Unix(1900000000, 0), l.Expires)

	for _, agent := range []string{"fresh", "other", "remote", "nobody"} {
		_, err := c.BrowserLink(context.Background(), chatapi.By{Operator: true}, agent)
		require.Error(t, err, agent)
		assert.Contains(t, err.Error(), "no browser of agent \""+agent+"\" to show you", "one refusal for every case")
	}
	assert.Equal(t, []string{vault}, asked(), "no other agent's handle was sent")
	_, ok := handles.Kept("fresh")
	assert.False(t, ok, "asking made no handle for an agent that has none")

	_, err = chatapi.Features{AgentFeature: agentops.Service{Reach: c.AgentFeature.Reach}}.BrowserLink(context.Background(), chatapi.By{Operator: true}, "vault")
	require.Error(t, err, "a node with no view gives no link")
}

func TestTheBrowserCommandSaysWhenTheServerFailed(t *testing.T) {
	handles, err := agenthandle.Load(filepath.Join(t.TempDir(), "agent-handles.json"))
	require.NoError(t, err)
	_, err = handles.Handle("vault")
	require.NoError(t, err)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(ts.Close)
	cat := upstream.NewCatalog(upstream.New(config.MCPUpstream{Name: "browser", URL: ts.URL + "/mcp", PerAgent: true, View: true,
		Tools: map[string]config.UpstreamTool{"q": {}}}, func() (string, error) { return "tok", nil }))
	c := chatapi.Features{AgentFeature: agentops.Service{Views: browserViews{handles: handles, upstreams: cat},
		Reach: reach.Agents{Auth: routeTag("home"), Lookup: func(string) (core.Profile, core.State, bool) {
			return core.Profile{Name: "vault", Tags: []string{"home"}}, core.Running, true
		}}}}
	_, err = c.BrowserLink(context.Background(), chatapi.By{Operator: true}, "vault")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "500")
}

// A browser link is decided for one agent. If another, with a handle of its
// own, is registered under its name before the handle is read, no link is
// asked for either handle (#1142).
func TestABrowserLinkDecidedForOneAgentIsNotIssuedForItsSuccessor(t *testing.T) {
	url, asked := browserServer(t)
	handles, err := agenthandle.Load(filepath.Join(t.TempDir(), "agent-handles.json"))
	require.NoError(t, err)
	alices, err := handles.Handle("vault")
	require.NoError(t, err)
	cat := upstream.NewCatalog(upstream.New(config.MCPUpstream{Name: "browser", URL: url, PerAgent: true, View: true,
		Tools: map[string]config.UpstreamTool{"q": {}}}, func() (string, error) { return "tok", nil }))
	reg := registry.New()
	require.NoError(t, reg.AddTemp(core.Profile{Name: "vault", User: "alice"}, registry.TempInfo{}))

	var bobs string
	var once sync.Once
	lookup := func(n string) (core.Profile, core.State, bool) {
		p, st, ok := reg.Lookup(n)
		once.Do(func() {
			// alice's vault is killed and its handle retired; bob's vault
			// takes the name and uses a per-agent server.
			require.NoError(t, reg.Remove("vault"))
			require.NoError(t, handles.Retire("vault"))
			require.NoError(t, reg.AddTemp(core.Profile{Name: "vault", User: "bob"}, registry.TempInfo{}))
			bobs, err = handles.Handle("vault")
			require.NoError(t, err)
		})
		return p, st, ok
	}
	c := chatapi.Features{AgentFeature: agentops.Service{Views: browserViews{handles: handles, upstreams: cat},
		Reach: reach.Agents{Auth: allowEvery{}, Lookup: lookup, Instance: reg.Instance}}}

	_, err = c.BrowserLink(context.Background(), alicePerson, "vault")
	require.Error(t, err)
	assert.Contains(t, err.Error(), `no browser of agent "vault" to show you`)
	require.NotEqual(t, alices, bobs, "the two agents hold distinct handles")
	assert.Empty(t, asked(), "no link was asked for, for bob's handle or alice's")

	l, err := c.BrowserLink(context.Background(), chatapi.By{Person: "bob"}, "vault")
	require.NoError(t, err)
	assert.Equal(t, "http://view.example:6080/v/"+bobs+"/", l.URL, "bob still gets his own")
}
