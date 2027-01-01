package daemon

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/agentops"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/command"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/harvest"
	"github.com/yaad-index/personal-agent-orchestrator/internal/launch"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mcpsrv"
	"github.com/yaad-index/personal-agent-orchestrator/internal/reach"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/route"
	"github.com/yaad-index/personal-agent-orchestrator/internal/temp"
	"github.com/yaad-index/personal-agent-orchestrator/internal/upstream"
	"github.com/yaad-index/personal-agent-orchestrator/internal/workdir"
)

type agentList []registry.AgentView

func (l agentList) Agents() []registry.AgentView { return l }

// listOnly lets the operator list the agents named, and nothing else.
type listOnly map[string]bool

func (m listOnly) Allow(s access.Subject, a access.Action, r access.Resource) bool {
	return s == access.Operator && a == access.List && r.Kind == access.ResourceAgent && m[r.Name]
}

// The node operator lists every agent regardless of grants.
func TestChatAgentsListsAllForNodeOperator(t *testing.T) {
	c := chatCommands{agents: agentops.Service{
		Listed: agentList{
			{Profile: core.Profile{Name: "bee", Tags: []string{"ops"}}, State: core.Running, Instance: 1},
			{Profile: core.Profile{Name: "hidden", Tags: []string{"secret"}}, State: core.Running, Instance: 2},
			{Profile: core.Profile{Name: "wasp"}, State: core.Stopped, Instance: 3},
		}.Agents,
		Reach: reach.Agents{Auth: listOnly{"bee": true, "wasp": true}},
	}}
	got, err := c.Agents(context.Background(), command.By{Operator: true})
	require.NoError(t, err)
	assert.Equal(t, []command.Agent{
		{Name: "bee", Tags: []string{"ops"}, State: "running"},
		{Name: "hidden", Tags: []string{"secret"}, State: "running"},
		{Name: "wasp", Tags: []string{}, State: "stopped"},
	}, got)

	c.agents.Reach.Auth = nil
	got, err = c.Agents(context.Background(), command.By{Operator: true})
	require.NoError(t, err)
	assert.Len(t, got, 3, "no authorizer is the operator-only fallback, which lets the operator see all")

	// with modes: a mode other than ask is shown. The mode is read by name,
	// so an agent whose name was registered again since the snapshot (hidden,
	// now instance 9) is left out rather than shown with its successor's mode.
	c.agents.Reach.Instance = func(n string) (uint64, bool) {
		return map[string]uint64{"bee": 1, "hidden": 9, "wasp": 3}[n], true
	}
	c.agents.Mode = func(string) core.Mode { return core.ModeAuto }
	got, err = c.Agents(context.Background(), command.By{Operator: true})
	require.NoError(t, err)
	modes := map[string]string{}
	for _, a := range got {
		modes[a.Name] = a.Mode
	}
	assert.Equal(t, map[string]string{"bee": "auto", "wasp": "auto"}, modes)
	c.agents.Mode = func(string) core.Mode { return core.ModeAsk }
	got, err = c.Agents(context.Background(), command.By{Operator: true})
	require.NoError(t, err)
	assert.Empty(t, got[0].Mode, "ask is not shown")
}

// Whether an agent is listed to a person, and the tags and state it shows,
// come from one snapshot of its registration: if the name is registered again
// for them after the snapshot, the agent of the snapshot is still not theirs
// to see (#1142).
func TestAPersonIsNotListedAnAgentWhoseNameTheyTookAfterTheSnapshot(t *testing.T) {
	c := chatCommands{agents: agentops.Service{
		Listed: agentList{{Profile: core.Profile{Name: "bee", User: "bob", Tags: []string{"bobs"}}, State: core.Running, Instance: 1}}.Agents,
		Reach: reach.Agents{Auth: allowEvery{},
			Lookup: func(n string) (core.Profile, core.State, bool) {
				return core.Profile{Name: n, User: "alice"}, core.Stopped, true
			},
			Instance: func(string) (uint64, bool) { return 2, true }},
	}}
	got, err := c.Agents(context.Background(), alicePerson)
	require.NoError(t, err)
	assert.Empty(t, got, "bob's bee of the snapshot is not listed to alice")
	got, err = c.Agents(context.Background(), command.By{Person: "bob"})
	require.NoError(t, err)
	assert.Equal(t, []command.Agent{{Name: "bee", Tags: []string{"bobs"}, State: "running"}}, got)
}

func TestNamedChatCallerSeesOnlyOwnAgents(t *testing.T) {
	auth := access.Matrix{
		AgentUser: func(name string) string { return name },
		Policy:    access.TagPolicy{Person: func(string) (bool, []string) { return false, []string{"team"} }},
	}
	c := chatCommands{agents: agentops.Service{
		Listed: agentList{
			{Profile: core.Profile{Name: "mine", User: "mine", Tags: []string{"team", "private"}}},
			{Profile: core.Profile{Name: "other", User: "other", Tags: []string{"team"}}},
		}.Agents,
		Reach: reach.Agents{Auth: auth},
	}}
	reply := command.Run(context.Background(), c, command.Caller{By: command.By{Person: "mine"}}, "/pao agents").Reply
	assert.Contains(t, reply, "mine")
	assert.NotContains(t, reply, "other")
	assert.NotContains(t, reply, "private")
	got, err := c.Agents(context.Background(), command.By{Person: "mine"})
	require.NoError(t, err)
	assert.Equal(t, []command.Agent{{Name: "mine", State: "stopped", Tags: []string{"team"}}}, got)
	c.agents.Reach.Auth = access.Matrix{}
	got, err = c.Agents(context.Background(), command.By{Person: "mine", Operator: true})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "mine", got[0].Name)
}

func TestChatProfilesRequireHeldTags(t *testing.T) {
	c := chatCommands{
		agents: agentops.Service{Reach: reach.Agents{Auth: access.Matrix{
			ProfileTag: func(string) bool { return true },
			Policy:     access.TagPolicy{Person: func(string) (bool, []string) { return false, []string{"team"} }},
		}}},
		tagNames: func() []string { return []string{"team", "hidden"} },
		launchProfiles: func() ([]mcpsrv.LaunchProfileInfo, error) {
			return []mcpsrv.LaunchProfileInfo{{Name: "team"}, {Name: "hidden"}}, nil
		},
	}
	reply := command.Run(context.Background(), c, command.Caller{By: command.By{Person: "mine"}}, "/pao profiles").Reply
	assert.Equal(t, "profiles: team\ntags: team", reply)
}

type chatLaunch struct{}

func (chatLaunch) Ensure(context.Context, core.Profile) (bool, error) { return true, nil }
func (chatLaunch) Channels() []string                                 { return []string{"mine", "other"} }
func (chatLaunch) HasChannel(name string) bool                        { return name == "mine" || name == "other" }
func (chatLaunch) Bind(string, string) error                          { return nil }
func (chatLaunch) Unbind(string)                                      {}

func TestPersonalChatSpawn(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"team", "hidden"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name+".yaml"), []byte(goodProfileYAML(name)), 0600))
	}
	policy := access.TagPolicy{Person: func(string) (bool, []string) { return false, []string{"team"} }}
	mgr := &temp.Manager{
		Undefined: func([]string) (string, bool) { return "", false },
		Registry:  registry.New(), TagPolicy: policy,
		Person:   func(name string) bool { return name == "caller" || name == "another" },
		Channels: chatLaunch{}, Starter: chatLaunch{},
		Workdirs:       &workdir.Provisioner{Root: t.TempDir()},
		LaunchProfiles: func() (*launch.Set, error) { return launch.LoadDir(dir) },
	}
	c := chatCommands{
		agents: agentops.Service{Temps: mgr,
			Owners: owners{Channels: []config.Channel{{Name: "mine", Owner: "caller"}, {Name: "other", Owner: "another"}}},
			Reach:  reach.Agents{Auth: access.Matrix{Policy: policy, ProfileTag: func(string) bool { return true }}}},
	}
	spawn := func(channel, profile string) string {
		t.Helper()
		done := make(chan string, 1)
		caller := command.Caller{By: command.By{Person: "caller", Operator: false}, Channel: channel, Later: func(_ context.Context, msg string) { done <- msg }}
		res := command.Run(t.Context(), c, caller, "/pao spawn "+profile+" scout")
		require.Contains(t, res.Reply, "spawning")
		select {
		case msg := <-done:
			return msg
		case <-time.After(5 * time.Second):
			t.Fatal("missing spawn result")
			return ""
		}
	}
	for _, flag := range []string{"--seed latest", "--take-over"} {
		by := command.By{Person: "caller"}
		res := command.Run(t.Context(), c, command.Caller{By: by, Channel: "mine"}, "/pao spawn team "+flag)
		require.Contains(t, res.Reply, "only the operator")
		// The command parser rejects both flags before dispatch. Exercise the daemon guard too.
		seed := ""
		if flag == "--seed latest" {
			seed = "latest"
		}
		_, err := c.Spawn(t.Context(), by, "team", "scout", "mine", flag == "--take-over", seed)
		require.ErrorIs(t, err, apitypes.ErrNotFound)
	}
	anonymous := c
	anonymous.agents.Reach.Auth = allowAll{}
	_, err := anonymous.Spawn(t.Context(), command.By{}, "team", "scout", "unknown", false, "")
	require.ErrorIs(t, err, apitypes.ErrNotFound)
	require.Contains(t, spawn("unknown", "team"), "failed: not found")
	require.Contains(t, spawn("other", "team"), "failed: not found")
	require.Contains(t, spawn("mine", "hidden"), "failed: not found")
	require.Contains(t, spawn("mine", "team"), "scout is ready")
	p, _, ok := mgr.Registry.Lookup("scout")
	require.True(t, ok)
	assert.Equal(t, "caller", p.User)
	named := reach.Caller{Person: "caller", Operator: true}
	for _, tc := range []struct {
		by               reach.Caller
		name, user, want string
	}{
		{named, "self", "", "caller"}, {named, "override", "another", "caller"}, {reach.Admin, "assigned", "another", "another"},
	} {
		_, err := c.agents.Spawn(t.Context(), tc.by, apitypes.SpawnRequestJSON{Profile: "team", Name: tc.name, Channel: "mine", User: tc.user})
		require.NoError(t, err)
		got, _, ok := mgr.Registry.Lookup(tc.name)
		require.True(t, ok)
		require.Equal(t, tc.want, got.User)
	}
}

func (chatLaunch) Handle(name string) (string, bool) { return name, true }
func (chatLaunch) ViewLink(context.Context, string) (upstream.ViewLink, error) {
	return upstream.ViewLink{URL: "/view"}, nil
}

func TestPersonalChatControl(t *testing.T) {
	reg := registry.New()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a file"), []byte("output"), 0600))
	require.NoError(t, reg.AddTemp(core.Profile{Name: "worker", User: "owner", Tags: []string{"team"}, Workdir: dir}, registry.TempInfo{}))
	tags := []string{"team"}
	auth := access.Matrix{AgentUser: userIn(reg), Policy: access.TagPolicy{Person: func(string) (bool, []string) { return false, tags }}}
	store := harvest.New(t.TempDir(), auth)
	probe := &restartProbe{}
	mgr := &temp.Manager{Registry: reg, Auth: auth, Harvests: store, Plane: probe, Channels: chatLaunch{}, Workdirs: &workdir.Provisioner{Root: t.TempDir()}}
	life := lifecycle{reg: reg, plane: probe, follow: probe, router: route.New(reg, probe, nil)}
	c := chatCommands{
		agents: agentops.Service{Reach: reach.Agents{Auth: auth, Lookup: reg.Lookup, Instance: reg.Instance}, Views: chatLaunch{}, Registry: reg, Temps: mgr, Store: store},
		life:   &lifecycleAPI{auth: auth, life: life},
	}
	run := func(person, text string) command.Result {
		return command.Run(t.Context(), c, command.Caller{By: command.By{Person: person}}, "/pao "+text)
	}
	refused := func(person string) {
		t.Helper()
		for _, action := range []string{"start", "stop", "restart", "kill", "collect"} {
			require.Contains(t, []string{temp.ErrNotFound.Error(), apitypes.ErrNotFound.Error(), `no agent "worker"`}, run(person, action+" worker").Reply, action)
		}
		require.Contains(t, run(person, "browser worker").Reply, "no browser")
	}
	refused("other")
	const discard = "kill worker --no-collect"
	require.Equal(t, `no agent "worker"`, run("other", discard).Reply)
	tags = nil
	refused("owner")
	tags = []string{"team"}
	require.Equal(t, "started worker", run("owner", "start worker").Reply)
	require.Equal(t, "restarted worker", run("owner", "restart worker").Reply)
	link := run("owner", "browser worker")
	require.True(t, link.Private)
	require.Contains(t, link.Reply, "/view")
	require.Equal(t, "stopped worker", run("owner", "stop worker").Reply)
	require.Contains(t, run("owner", "collect worker").Reply, "harvested")
	ms, err := store.List(access.Person("owner"))
	require.NoError(t, err)
	require.Len(t, ms, 1)
	read := "harvest " + ms[0].ID + " a file"
	require.Nil(t, run("other", read).File)
	require.Equal(t, &command.File{Name: "a file", Data: []byte("output")}, run("owner", read).File)
	tags = nil
	require.NotNil(t, run("owner", read).File)
	require.Nil(t, run("other", read).File)
	tags = []string{"team"}
	require.Contains(t, run("owner", discard).Reply, "worker is ended without collecting")
	after, err := store.List(access.Person("owner"))
	require.NoError(t, err)
	require.Equal(t, ms, after)
	require.NoError(t, reg.AddTemp(core.Profile{Name: "worker", User: "owner", Tags: []string{"team"}, Workdir: t.TempDir()}, registry.TempInfo{}))
	require.Contains(t, run("owner", "kill worker").Reply, "worker is killed")
}
