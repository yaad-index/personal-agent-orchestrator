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
	"github.com/yaad-index/personal-agent-orchestrator/internal/command"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/reach"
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
	c := chatCommands{agents: agentops.Service{Views: browserViews{handles: handles, upstreams: cat},
		Reach: reach.Agents{Auth: routeTag("home"), Lookup: func(n string) (core.Profile, core.State, bool) {
			p, ok := profiles[n]
			return p, core.Running, ok
		}}}}

	l, err := c.BrowserLink(context.Background(), command.By{Operator: true}, "vault")
	require.NoError(t, err)
	assert.Equal(t, "http://view.example:6080/v/"+vault+"/", l.URL, "asked by the agent's own handle")
	assert.Equal(t, time.Unix(1900000000, 0), l.Expires)

	for _, agent := range []string{"fresh", "other", "remote", "nobody"} {
		_, err := c.BrowserLink(context.Background(), command.By{Operator: true}, agent)
		require.Error(t, err, agent)
		assert.Contains(t, err.Error(), "no browser of agent \""+agent+"\" to show you", "one refusal for every case")
	}
	assert.Equal(t, []string{vault}, asked(), "no other agent's handle was sent")
	_, ok := handles.Kept("fresh")
	assert.False(t, ok, "asking made no handle for an agent that has none")

	_, err = chatCommands{agents: agentops.Service{Reach: c.agents.Reach}}.BrowserLink(context.Background(), command.By{Operator: true}, "vault")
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
	c := chatCommands{agents: agentops.Service{Views: browserViews{handles: handles, upstreams: cat},
		Reach: reach.Agents{Auth: routeTag("home"), Lookup: func(string) (core.Profile, core.State, bool) {
			return core.Profile{Name: "vault", Tags: []string{"home"}}, core.Running, true
		}}}}
	_, err = c.BrowserLink(context.Background(), command.By{Operator: true}, "vault")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "500")
}
