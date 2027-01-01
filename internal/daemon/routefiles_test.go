package daemon

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/adminapi"
	"github.com/yaad-index/personal-agent-orchestrator/internal/chatapi"
	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/identity"
	"github.com/yaad-index/personal-agent-orchestrator/internal/msgstore"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/route"
)

type assignedSession struct {
	restartProbe
	received []string
}

func (p *assignedSession) Deliver(_ context.Context, a core.Profile, m core.Message) error {
	p.received = append(p.received, a.Name+" "+m.Text)
	return nil
}

type assignedChat struct {
	layer *comm.Layer
	shown []string
}

func (c *assignedChat) Name() string { return "mine" }
func (c *assignedChat) Send(_ context.Context, m core.Message) error {
	for _, id := range c.layer.Destinations(c.Name(), m) {
		c.shown = append(c.shown, id+" "+m.Text)
	}
	return nil
}

func TestManagedAssignmentSurvivesBothRestarts(t *testing.T) {
	path, mf := channelNode(t, true)
	ctx := t.Context()
	start := func(first bool) {
		cfg, err := config.Load(path)
		require.NoError(t, err)
		owner := cfg.Orchestrator.Channels[0].Owner
		files := routingFiles(cfg, path, config.Loader{})
		defaults, err := files.defaults()
		require.NoError(t, err)
		reg := registry.New()
		require.NoError(t, reg.AddTemp(core.Profile{Name: "worker", User: owner}, registry.TempInfo{}))
		probe := &assignedSession{}
		router := route.New(reg, probe, probe)
		life := lifecycle{reg: reg, router: router, plane: probe, follow: probe}
		api := newDefaultsAPI(defaults, cfg.Orchestrator.Channels, router.Resolve)
		api.auth, api.by = allowAll{}, chatapi.By{Person: owner, Operator: true}
		store, err := msgstore.Open(filepath.Join(t.TempDir(), "messages.db"), 100)
		require.NoError(t, err)
		defer func() { require.NoError(t, store.Close()) }()
		ids, err := identity.Open(filepath.Join(t.TempDir(), "identity.db"))
		require.NoError(t, err)
		defer func() { require.NoError(t, ids.Close()) }()
		require.NoError(t, ids.AddOperator(owner))
		require.NoError(t, ids.Bind("mine", "123", owner))
		layer := comm.New(store, router)
		layer.SetIdentity(ids, nil)
		layer.SetScopes(map[string]comm.Scope{"mine": {Owner: owner}})
		layer.SetDefaults(api)
		chat := &assignedChat{layer: layer}
		layer.AddChannel(chat)
		layer.AddChannel(&recChannel{name: "local"})
		// A stream going elsewhere rules out incidental unaddressed delivery.
		require.NoError(t, layer.Bind("worker", "local"))
		if first {
			require.NoFileExists(t, mf)
			srv, err := adminapi.New(layer, "test", adminapi.WithDefaults(api))
			require.NoError(t, err)
			req := httptest.NewRequest("PUT", "/v1/channels/mine/default", strings.NewReader(`{"agent":"worker","mirror":true}`))
			req.Header.Set("Authorization", "Bearer test")
			w := httptest.NewRecorder()
			srv.Handler().ServeHTTP(w, req)
			require.Equal(t, 200, w.Code, w.Body.String())
			body, err := os.ReadFile(mf)
			require.NoError(t, err)
			assert.Contains(t, string(body), "mine: worker")
			// Rewriting the channels must keep the assignment.
			require.NoError(t, putIdentified(ctx, channelAPI(t, path, nil), uiChannel(2, "extra", "free1")))
		} else {
			require.Len(t, cfg.Orchestrator.Channels, 2)
		}
		send := func() {
			require.NoError(t, layer.SendEntry(ctx, "worker", 3, func(level int) (core.Message, bool) {
				return core.Message{Sender: "worker", Kind: core.MessageContent, Text: fmt.Sprint(level)}, true
			}, nil))
		}
		send()
		require.Equal(t, []string{"123 3"}, chat.shown)
		inbound := func() {
			result, err := layer.ReceiveFromChannel(ctx, comm.ChannelInbound{Channel: "mine", Sender: "123", Text: "run"})
			require.NoError(t, err)
			require.NotNil(t, result.Delivery, result.Reply)
		}
		inbound()
		require.NoError(t, life.Restart(ctx, "worker"))
		inbound()
		assert.Equal(t, []string{"worker run", "worker run"}, probe.received)
		send()
		assert.Equal(t, []string{"123 3", "123 3"}, chat.shown)
		layer.SetBindings([]comm.Binding{{Agent: "worker", To: comm.Dest{Kind: comm.DestPrivate, Name: owner, Channel: "mine"}, Level: 5}})
		send()
		assert.Equal(t, []string{"123 3", "123 3", "123 5"}, chat.shown, "one copy at the explicit level")
		if !first {
			_, err = api.ClearDefault(ctx, "mine")
			require.NoError(t, err)
		}
	}
	start(true)
	start(false)
	cfg, err := config.Load(path)
	require.NoError(t, err)
	require.NotNil(t, cfg.ManagedRoutes.Assignments)
	assert.Empty(t, cfg.ManagedRoutes.Assignments.Defaults)
	assert.Empty(t, cfg.ManagedRoutes.Assignments.Mirrors)
}

func TestManagedRoutingPreservesIndependentLevelsAndClears(t *testing.T) {
	path, _ := channelNode(t, true)
	load := func() routeFiles {
		cfg, err := config.Load(path)
		require.NoError(t, err)
		return routingFiles(cfg, path, config.Loader{})
	}
	files := load()
	streams, err := files.streams()
	require.NoError(t, err)
	require.NoError(t, streams.set("bee", savedStream{Channel: "mine", Level: 3, Viewer: operatorViewer}))
	r := newBindingRig(t)
	open := func(f routeFiles) *bindingSet {
		s, err := f.loadBindingSet(r.path(), r.cfg, r.layer, func(string) bool { return true }, isAgentIn(rigAgents), usersIn(rigAgents))
		require.NoError(t, err)
		return s
	}
	b := open(files)
	_, err = b.add(config.Binding{Agent: "bee", To: "group:team", Level: 4})
	require.NoError(t, err)
	again := load()
	s, err := again.streams()
	require.NoError(t, err)
	assert.Equal(t, streams.all(), s.all())
	restored := open(again)
	require.Equal(t, b.list(""), restored.list(""))
	require.NoError(t, s.forget("bee"))
	_, err = restored.remove("bee", "stdout", "group:team")
	require.NoError(t, err)
	last := load()
	require.NotNil(t, last.snapshot.Streams)
	require.NotNil(t, last.snapshot.Bindings)
	assert.Empty(t, *last.snapshot.Streams)
	assert.Empty(t, *last.snapshot.Bindings)
}

func TestManagedAssignmentMigrationAndFailedWrite(t *testing.T) {
	path, mf := channelNode(t, true)
	cfg, err := config.Load(path)
	require.NoError(t, err)
	dir := cfg.Orchestrator.StateDir
	require.NoError(t, os.MkdirAll(dir, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, defaultsFile), []byte(`{"defaults":{"mine":"worker"}}`), 0600))
	d, err := routingFiles(cfg, path, config.Loader{}).defaults()
	require.NoError(t, err)
	assert.Equal(t, "worker", d.Document().Defaults["mine"])
	require.NoError(t, os.WriteFile(mf, []byte("unknown-setting: true\n"), 0600))
	_, err = d.Assign("mine", "worker", true)
	require.Error(t, err)
	assert.Empty(t, d.Document().Mirrors)
	require.NoError(t, os.WriteFile(mf, []byte("{}\n"), 0600))
	_, err = d.Assign("mine", "worker", true)
	require.NoError(t, err)
	assert.Equal(t, "worker", d.Document().Mirrors["mine"])
	_, err = d.Clear("mine")
	require.NoError(t, err)
	next, err := config.Load(path)
	require.NoError(t, err)
	restored, err := routingFiles(next, path, config.Loader{}).defaults()
	require.NoError(t, err)
	assert.Empty(t, restored.Document().Defaults)
	assert.Empty(t, restored.Document().Mirrors)
}
