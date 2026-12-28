package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/command"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/defaultagent"
	"github.com/yaad-index/personal-agent-orchestrator/internal/msgstore"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/route"
)

// ownedBindings is a node of alice's, its operator, with her channel chat and its
// group team, bob's channel bchat and its group crew, and the agents bee and
// hive of alice's and wasp of bob's. The operator reaches bee and wasp, not hive;
// bob, who is not the operator, reaches wasp.
type ownedBindings struct {
	api standingAPI
	cfg *config.Config
	dir string
}

func newOwnedBindings(t *testing.T, saved ...config.Binding) ownedBindings {
	t.Helper()
	dir := t.TempDir()
	reg := registry.New()
	for _, p := range []core.Profile{{Name: "bee", User: "alice"}, {Name: "hive", User: "alice"}, {Name: "wasp", User: "bob"}} {
		require.NoError(t, reg.Add(p))
	}
	st, err := msgstore.Open(filepath.Join(dir, "m.db"), 100)
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })
	layer := comm.New(st, route.New(reg, nil, nil))
	layer.AddChannel(&recChannel{name: "local"})
	layer.AddChannel(&recChannel{name: "chat"})
	layer.AddChannel(&recChannel{name: "bchat"})
	cfg := &config.Config{
		Orchestrator: config.Orchestrator{Level: 2, Owner: "alice", Channels: []config.Channel{
			{Name: "chat", Owner: "alice", Groups: []config.Group{{ID: "-5", Name: "team", Members: config.MembersOperators}}},
			{Name: "bchat", Owner: "bob", Groups: []config.Group{{ID: "-6", Name: "crew", Members: config.MembersOperators}}},
		}},
		Profiles: []core.Profile{{Name: "bee", User: "alice"}, {Name: "hive", User: "alice"}, {Name: "wasp", User: "bob"}},
	}
	if len(saved) > 0 {
		b, err := json.Marshal(saved)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(dir, "bindings.json"), b, 0o600))
	}
	set, err := (routeFiles{}).loadBindingSet(filepath.Join(dir, "bindings.json"), cfg, layer, func(n string) bool { return n == "alice" || n == "bob" }, profilesIn(cfg), userIn(reg))
	require.NoError(t, err)
	auth := access.Matrix{Grants: grantsOf{
		"operator":   {{Subject: access.Operator, Kind: access.ResourceAgent, Name: "bee"}, {Subject: access.Operator, Kind: access.ResourceAgent, Name: "wasp"}},
		"person:bob": {{Subject: access.Person("bob"), Kind: access.ResourceAgent, Name: "wasp"}},
	}}
	return ownedBindings{api: standingAPI{auth: auth, reg: reg, set: set, owners: ownersOf(cfg)}, cfg: cfg, dir: dir}
}

var (
	aliceOperator = command.By{Person: "alice", Operator: true}
	bobPerson     = command.By{Person: "bob"}
)

// A binding is made only by its destination's owner, of their own user's agent,
// and of one they reach; the operator has no exception (ADR-0128 point 3 and its
// acceptance cases).
func TestOnlyADestinationsOwnerBindsTheirOwnAgentToIt(t *testing.T) {
	o := newOwnedBindings(t)
	ctx := context.Background()
	bind := func(by command.By, agent, to string) error {
		_, err := o.api.bindBy(ctx, by, local.StandingJSON{Agent: agent, To: to})
		return err
	}

	err := bind(aliceOperator, "wasp", "group:crew")
	assert.ErrorIs(t, err, local.ErrNotFound, "alice, the operator, binding bob's agent to bob's channel")
	assert.Equal(t, `no destination "group:crew" that you may bind to`, err.Error())
	assert.Equal(t, err.Error(), strings.ReplaceAll(bind(aliceOperator, "wasp", "group:nope").Error(), "nope", "crew"), "answered as one that does not exist")
	err = bind(aliceOperator, "wasp", "group:team")
	assert.ErrorIs(t, err, local.ErrBadRequest, "another user's agent, on her own channel")
	assert.ErrorContains(t, err, `group:team is alice's and agent "wasp" is bob's`)
	err = bind(aliceOperator, "hive", "group:team")
	assert.ErrorIs(t, err, local.ErrNotFound, "her own user's agent she does not reach is unknown")
	assert.Equal(t, `no agent "hive"`, err.Error())
	assert.ErrorIs(t, bind(command.By{Operator: true}, "bee", "group:team"), errNoPerson, "a caller with no identity")
	assert.ErrorIs(t, bind(bobPerson, "bee", "group:crew"), local.ErrNotFound, "an agent out of bob's reach")
	assert.Empty(t, o.api.set.list(""), "nothing is bound")

	require.NoError(t, bind(aliceOperator, "bee", "group:team"))
	require.NoError(t, bind(aliceOperator, "bee", "private:alice"))
	require.NoError(t, bind(aliceOperator, "bee", "channel:local"), "the node's own channel is its owner's")
	require.NoError(t, bind(bobPerson, "wasp", "group:crew"), "bob, who is not the operator, binds his own agent to his own channel")

	_, err = o.api.unbindBy(ctx, aliceOperator, local.StandingJSON{Agent: "wasp", To: "group:crew"})
	assert.ErrorIs(t, err, local.ErrNotFound, "nor does the operator remove what is bound to bob's")
	_, err = o.api.unbindBy(ctx, bobPerson, local.StandingJSON{Agent: "bee", To: "group:team"})
	assert.ErrorIs(t, err, local.ErrNotFound, "nor bob what is bound to alice's")

	list, err := o.api.bindingsBy(ctx, bobPerson, "")
	require.NoError(t, err)
	require.Len(t, list.Bindings, 1, "bob is shown what is bound to his own")
	assert.Equal(t, "group:crew", list.Bindings[0].To)
	list, err = o.api.Bindings(ctx, "")
	require.NoError(t, err)
	assert.Len(t, list.Bindings, 4, "the operator, every binding of an agent she reaches")

	_, err = o.api.unbindBy(ctx, bobPerson, local.StandingJSON{Agent: "wasp", To: "group:crew"})
	require.NoError(t, err)
}

// The operator surface binds as the node's owner.
func TestTheOperatorSurfaceBindsAsTheNodesOwner(t *testing.T) {
	o := newOwnedBindings(t)
	ctx := context.Background()
	_, err := o.api.Bind(ctx, local.StandingJSON{Agent: "wasp", To: "group:crew"})
	assert.ErrorIs(t, err, local.ErrNotFound)
	_, err = o.api.Bind(ctx, local.StandingJSON{Agent: "bee", To: "group:team"})
	require.NoError(t, err)
	_, err = o.api.Unbind(ctx, local.StandingJSON{Agent: "bee", To: "group:team"})
	require.NoError(t, err)

	o.api.owners.node = ""
	_, err = o.api.Bind(ctx, local.StandingJSON{Agent: "bee", To: "group:team"})
	assert.ErrorIs(t, err, errNoPerson, "a node with no owner binds nothing from its operator surface")
}

// A binding kept from before that breaks the rule is dropped as the node starts.
func TestASavedBindingOfAnAgentNotItsDestinationOwnersIsDropped(t *testing.T) {
	o := newOwnedBindings(t,
		config.Binding{Agent: "wasp", Stream: config.StreamStdout, To: "group:team", Level: 2},
		config.Binding{Agent: "bee", Stream: config.StreamStdout, To: "group:team", Level: 2},
	)
	got := o.api.set.list("")
	require.Len(t, got, 1)
	assert.Equal(t, "bee", got[0].Agent)
}

type pausedLogs map[string]bool

func (p pausedLogs) PauseLog(agent string, pause bool) error {
	p[agent] = pause
	return nil
}

// An agent's log channel is a view control: the operator's on every channel, and
// its owner's on theirs (ADR-0128 point 2).
func TestALogChannelIsPausedByItsOwnerOrTheOperator(t *testing.T) {
	profiles := map[string]core.Profile{
		"wasp": {Name: "wasp", User: "bob", LogChannel: "blog"},
		"bee":  {Name: "bee", User: "alice", LogChannel: "alog"},
	}
	logs := pausedLogs{}
	c := chatCommands{
		auth: access.Matrix{Grants: grantsOf{"person:bob": {{Subject: access.Person("bob"), Kind: access.ResourceAgent, Tag: "any"}, {Subject: access.Person("bob"), Kind: access.ResourceAgent, Name: "wasp"}, {Subject: access.Person("bob"), Kind: access.ResourceAgent, Name: "bee"}}}},
		profiles: func(n string) (core.Profile, core.State, bool) {
			p, ok := profiles[n]
			return p, core.Running, ok
		},
		logs:   logs,
		owners: owners{channels: []config.Channel{{Name: "blog", Owner: "bob"}, {Name: "alog", Owner: "alice"}}, node: "alice"},
	}
	ctx := context.Background()
	require.NoError(t, c.Log(ctx, bobPerson, "wasp", "pause"), "bob's agent, on bob's log channel")
	assert.True(t, logs["wasp"])
	assert.Error(t, c.Log(ctx, bobPerson, "bee", "pause"), "an agent bob reaches whose log channel is alice's")
	assert.Error(t, c.Log(ctx, command.By{Person: "carol"}, "wasp", "resume"), "someone who reaches nothing")
	require.NoError(t, c.Log(ctx, aliceOperator, "wasp", "resume"), "the operator's, on every channel")
	assert.False(t, logs["wasp"])
	_, paused := logs["bee"]
	assert.False(t, paused)
}

// A channel whose owner changes keeps no binding, stream or default of its
// former owner's agents, and what is not the channel's is kept (ADR-0128 point 3).
func TestAChangeOfOwnerClearsWhatTheFormerOwnerBoundToTheChannel(t *testing.T) {
	o := newOwnedBindings(t,
		config.Binding{Agent: "bee", To: "group:team"},
		config.Binding{Agent: "hive", To: "group:team"},
		config.Binding{Agent: "bee", To: "private:alice"},
		config.Binding{Agent: "wasp", To: "group:crew"},
	)
	chat := o.cfg.Orchestrator.Channels[0]
	require.NoError(t, o.api.set.clearChannel(chat, "bob"))
	var left []string
	for _, b := range o.api.set.list("") {
		left = append(left, b.Agent+" "+b.To)
	}
	assert.ElementsMatch(t, []string{"bee private:alice", "wasp group:crew"}, left)
	b, err := os.ReadFile(filepath.Join(o.dir, "bindings.json"))
	require.NoError(t, err)
	assert.NotContains(t, string(b), "group:team", "dropped from what is kept too")

	defaults, err := defaultagent.Open(filepath.Join(o.dir, "defaults.json"))
	require.NoError(t, err)
	for _, k := range []string{"chat", "group:team", "bchat"} {
		_, err := defaults.Set(k, "bee")
		require.NoError(t, err)
	}
	require.NoError(t, clearChannelDefaults(defaults, chat, "bob", userIn(o.api.reg)))
	assert.Equal(t, map[string]string{"bchat": "bee"}, defaults.Document().Defaults)
}

// A stream to a channel whose owner changes is dropped, and so, at start, is one
// kept from before that binds an agent not of its channel's owner's user.
func TestAStreamToAChannelOfAnotherOwnerIsDropped(t *testing.T) {
	r := newStreamRig(t)
	require.NoError(t, r.sc.SetStream("bee", "chat", 2, ""))
	require.NoError(t, r.sc.clearChannel("local", "bob"))
	_, bound := r.layer.Bound("bee")
	assert.True(t, bound, "a stream to another channel is kept")
	require.NoError(t, r.sc.clearChannel("chat", "bob"))
	_, bound = r.layer.Bound("bee")
	assert.False(t, bound)
	assert.Empty(t, r.sc.saved.all())

	require.NoError(t, r.sc.SetStream("bee", "chat", 2, ""))
	r.layer.Unbind("bee")
	r.sc.owners = &owners{channels: []config.Channel{{Name: "chat", Owner: "bob"}}, node: "alice"}
	r.sc.restore()
	_, bound = r.layer.Bound("bee")
	assert.False(t, bound, "bob's channel does not follow alice's agent")
	assert.Empty(t, r.sc.saved.all())

	require.NoError(t, r.sc.saved.set("bee", savedStream{Channel: "local", Level: 2}))
	r.sc.restore()
	ch, bound := r.layer.Bound("bee")
	assert.True(t, bound && ch == "local", "the node owner's channel follows their agent")
}

func TestAClaimThatChangesAnOwnerClearsTheBindingsStreamsAndDefaultsTogether(t *testing.T) {
	o := newOwnedBindings(t, config.Binding{Agent: "bee", To: "group:team"}, config.Binding{Agent: "wasp", To: "group:crew"})
	sc := &streamControl{layer: o.api.set.layer, reg: o.api.reg, views: newViews(), level: 1}
	require.NoError(t, sc.SetStream("bee", "chat", 2, ""))
	defaults, err := defaultagent.Open(filepath.Join(o.dir, "defaults.json"))
	require.NoError(t, err)
	_, err = defaults.Set("chat", "bee")
	require.NoError(t, err)

	require.NoError(t, clearFormerOwners(o.api.set, sc, defaults)(o.cfg.Orchestrator.Channels[0], "bob"))
	assert.Len(t, o.api.set.list(""), 1, "wasp's binding to bob's crew is kept")
	_, bound := sc.layer.Bound("bee")
	assert.False(t, bound)
	assert.Empty(t, defaults.Document().Defaults)
}

// A change of owner whose clearing fails at any step is kept until it is
// finished: what the steps before it cleared stays cleared, and the next start
// clears the rest (ADR-0128 point 3).
func TestAChangeOfOwnerWhoseClearingFailsIsFinishedAtTheNextStart(t *testing.T) {
	for _, failing := range []string{"bindings", "streams", "defaults"} {
		t.Run(failing, func(t *testing.T) {
			o := newOwnedBindings(t, config.Binding{Agent: "bee", To: "group:team"})
			streamsDir, defaultsDir := t.TempDir(), t.TempDir()
			saved, err := loadSavedStreams(filepath.Join(streamsDir, "streams.json"))
			require.NoError(t, err)
			sc := &streamControl{layer: o.api.set.layer, reg: o.api.reg, views: newViews(), level: 1, saved: saved}
			require.NoError(t, sc.SetStream("bee", "chat", 2, ""))
			defaults, err := defaultagent.Open(filepath.Join(defaultsDir, "defaults.json"))
			require.NoError(t, err)
			_, err = defaults.Set("chat", "bee")
			require.NoError(t, err)
			_, err = defaults.Set(comm.DefaultKey("team"), "hive")
			require.NoError(t, err)
			changes := &ownerChanges{path: filepath.Join(t.TempDir(), ownerChangesFile)}
			was := o.cfg.Orchestrator.Channels[0]
			require.NoError(t, changes.begin(was, "bob"))

			blocked := map[string]string{"bindings": o.dir, "streams": streamsDir, "defaults": defaultsDir}[failing]
			require.NoError(t, os.Chmod(blocked, 0o500))
			err = clearFormerOwners(o.api.set, sc, defaults)(was, "bob")
			require.NoError(t, os.Chmod(blocked, 0o700))
			require.Error(t, err)

			_, bound := sc.layer.Bound("bee")
			switch failing {
			case "bindings":
				assert.Len(t, o.api.set.list(""), 1, "nothing is cleared yet")
				assert.True(t, bound)
				assert.Len(t, defaults.Document().Defaults, 2)
			case "streams":
				assert.Empty(t, o.api.set.list(""), "the bindings are cleared")
				assert.True(t, bound, "the stream is not")
				assert.Len(t, defaults.Document().Defaults, 2)
			case "defaults":
				assert.Empty(t, o.api.set.list(""))
				assert.False(t, bound, "the bindings and the stream are cleared")
				assert.NotEmpty(t, defaults.Document().Defaults, "the defaults are not all")
			}
			pending, err := changes.read()
			require.NoError(t, err)
			require.Len(t, pending, 1, "the change is kept")

			running := slices.Clone(o.cfg.Orchestrator.Channels)
			running[0].Owner = "bob"
			changes.finish(running, clearFormerOwners(o.api.set, sc, defaults))
			assert.Empty(t, o.api.set.list(""))
			_, bound = sc.layer.Bound("bee")
			assert.False(t, bound)
			assert.Empty(t, defaults.Document().Defaults)
			pending, err = changes.read()
			require.NoError(t, err)
			assert.Empty(t, pending, "and is forgotten once finished")
		})
	}
}

// A recorded change is finished only for a channel the node runs with its new
// owner: one whose write failed is forgotten with nothing cleared, and one
// whose clearing fails again is kept for the next start.
func TestAnOwnerChangeIsFinishedOnlyForTheOwnerTheNodeRuns(t *testing.T) {
	changes := &ownerChanges{path: filepath.Join(t.TempDir(), ownerChangesFile)}
	require.NoError(t, changes.begin(config.Channel{Name: "chat", Owner: "alice"}, "bob"))
	require.NoError(t, changes.begin(config.Channel{Name: "team", Owner: "alice"}, "bob"))
	require.NoError(t, changes.begin(config.Channel{Name: "chat", Owner: "bob"}, "carol"))
	pending, err := changes.read()
	require.NoError(t, err)
	require.Len(t, pending, 2, "a second change of one channel before the start is one change")
	assert.Equal(t, ownerChange{Was: config.Channel{Name: "chat", Owner: "alice"}, Owner: "carol"}, pending[0], "from the first owner, so the clearing covers both before")
	require.NoError(t, changes.begin(config.Channel{Name: "chat", Owner: "carol"}, "bob"))
	var cleared []string
	fail := true
	clear := func(was config.Channel, owner string) error {
		if fail {
			return errors.New("no")
		}
		cleared = append(cleared, was.Name+":"+was.Owner+">"+owner)
		return nil
	}
	running := []config.Channel{{Name: "chat", Owner: "bob"}, {Name: "team", Owner: "alice"}}
	changes.finish(running, clear)
	pending, err = changes.read()
	require.NoError(t, err)
	require.Len(t, pending, 1, "team's change was never written, and is forgotten")
	assert.Equal(t, "chat", pending[0].Was.Name, "chat's failed again, and is kept")

	fail = false
	changes.finish(running, clear)
	assert.Equal(t, []string{"chat:alice>bob"}, cleared)
	pending, err = changes.read()
	require.NoError(t, err)
	assert.Empty(t, pending)
}

// A clearing that fails again at start leaves the new owner steering the
// channel until the next start, where it is tried again. What the new owner
// set meanwhile is kept then: only the former owner's streams and defaults
// are cleared (ADR-0128 point 3).
func TestAClearingTriedAgainKeepsWhatTheNewOwnerSetSince(t *testing.T) {
	o := newOwnedBindings(t)
	streamsDir, defaultsDir := t.TempDir(), t.TempDir()
	saved, err := loadSavedStreams(filepath.Join(streamsDir, "streams.json"))
	require.NoError(t, err)
	sc := &streamControl{layer: o.api.set.layer, reg: o.api.reg, views: newViews(), level: 1, saved: saved}
	require.NoError(t, sc.SetStream("bee", "chat", 2, ""))
	defaults, err := defaultagent.Open(filepath.Join(defaultsDir, "defaults.json"))
	require.NoError(t, err)
	_, err = defaults.Set(comm.DefaultKey("team"), "hive")
	require.NoError(t, err)
	changes := &ownerChanges{path: filepath.Join(t.TempDir(), ownerChangesFile)}
	was := o.cfg.Orchestrator.Channels[0]
	require.NoError(t, changes.begin(was, "bob"))
	running := slices.Clone(o.cfg.Orchestrator.Channels)
	running[0].Owner = "bob"

	require.NoError(t, os.Chmod(streamsDir, 0o500))
	changes.finish(running, clearFormerOwners(o.api.set, sc, defaults))
	require.NoError(t, os.Chmod(streamsDir, 0o700))
	pending, err := changes.read()
	require.NoError(t, err)
	require.Len(t, pending, 1, "the start's clearing failed, so it is kept")

	// bob steers his channel meanwhile
	_, err = defaults.Set("chat", "wasp")
	require.NoError(t, err)
	require.NoError(t, sc.SetStream("wasp", "chat", 2, ""))

	changes.finish(running, clearFormerOwners(o.api.set, sc, defaults))
	assert.Equal(t, map[string]string{"chat": "wasp"}, defaults.Document().Defaults, "alice's default on the team is cleared, bob's own kept")
	ch, bound := sc.layer.Bound("wasp")
	assert.True(t, bound, "bob's stream is kept")
	assert.Equal(t, "chat", ch)
	_, bound = sc.layer.Bound("bee")
	assert.False(t, bound, "alice's is cleared")
	pending, err = changes.read()
	require.NoError(t, err)
	assert.Empty(t, pending)
}
