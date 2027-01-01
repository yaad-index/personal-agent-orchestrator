package daemon

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/agentops"
	"github.com/yaad-index/personal-agent-orchestrator/internal/answers"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/command"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mcpsrv"
	"github.com/yaad-index/personal-agent-orchestrator/internal/prompt"
	"github.com/yaad-index/personal-agent-orchestrator/internal/reach"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/temp"
	"github.com/yaad-index/personal-agent-orchestrator/internal/upstream"
)

// allowEvery lets every subject do everything: what is refused under it is
// refused by the ownership boundary alone, as a tag both agents carry gives no
// one reach to another person's agent.
type allowEvery struct{}

func (allowEvery) Allow(access.Subject, access.Action, access.Resource) bool { return true }

// errPlaneReached is the kill an admin's request reaches once no feature stops it.
var errPlaneReached = errors.New("the control plane was asked to stop it")

type recordingPlane struct{ killed []string }

func (p *recordingPlane) Kill(_ context.Context, prof core.Profile) error {
	p.killed = append(p.killed, prof.Name)
	return errPlaneReached
}

type linkEvery struct{}

func (linkEvery) ViewLink(_ context.Context, agent string) (upstream.ViewLink, error) {
	return upstream.ViewLink{URL: "http://view.example/" + agent, Expires: time.Unix(1, 0)}, nil
}

type modeEvery struct{}

func (modeEvery) AgentMode(context.Context, string) (apitypes.AgentModeJSON, error) {
	return apitypes.AgentModeJSON{Mode: "ask"}, nil
}

func (modeEvery) SetAgentMode(_ context.Context, _, mode string) (apitypes.AgentModeJSON, error) {
	return apitypes.AgentModeJSON{Set: mode, Mode: mode}, nil
}

// twoPeople is a node of alice's, the admin, with bob as a second person:
// alice's agent ant and bob's agent wasp, carrying the same tag, under a matrix
// that allows everyone everything. local is alice's channel, chat bob's.
type twoPeople struct {
	c     chatCommands
	r     *streamRig
	plane *recordingPlane
	gate  *gate.Pending
}

func newTwoPeople(t *testing.T) twoPeople {
	t.Helper()
	r := newStreamRig(t)
	for name, user := range map[string]string{"ant": "alice", "wasp": "bob"} {
		wd := workdirWith(t, map[string]string{"notes/a.md": name + "'s note"})
		require.NoError(t, r.reg.AddTemp(core.Profile{Name: name, User: user, Tags: []string{"shared"}, Workdir: wd,
			Transcript: core.Transcript{Format: "claude-code", Path: r.transcript}}, registry.TempInfo{}))
	}
	cfg := &config.Config{Orchestrator: config.Orchestrator{Level: 2, Owner: "alice", Channels: []config.Channel{{Name: "chat", Owner: "bob"}}}}
	o := ownersOf(cfg)
	r.sc.owners = &o
	set, err := (routeFiles{}).loadBindingSet(filepath.Join(t.TempDir(), "bindings.json"), cfg, r.layer,
		func(n string) bool { return n == "alice" || n == "bob" }, func(n string) bool { _, _, ok := r.reg.Lookup(n); return ok }, userIn(r.reg))
	require.NoError(t, err)

	var auth access.Authorizer = allowEvery{}
	plane := &recordingPlane{}
	pending := gate.NewPending(gate.NotifyFunc(func(context.Context, string) error { return nil }))
	pending.Owner = userIn(r.reg)
	listed := func() []mcpsrv.AgentInfo {
		var out []mcpsrv.AgentInfo
		for _, a := range r.reg.All() {
			out = append(out, mcpsrv.AgentInfo{Name: a.Profile.Name, Tags: a.Profile.Tags, State: "running"})
		}
		return out
	}
	agents := reach.Agents{Auth: auth, Lookup: r.reg.Lookup}
	c := chatCommands{
		streams:  newStreamAPI(auth, r.sc, nil, o),
		standing: newStandingAPI(auth, r.reg, set, o),
		agents: agentops.Service{Reach: agents, Registry: r.reg, Listed: listed, Views: linkEvery{}, Modes: modeEvery{},
			Temps: &temp.Manager{Registry: r.reg, Auth: auth, Plane: plane}},
		answers: answers.Service{Gate: pending, Menus: prompt.NewPending(nil)},
	}
	return twoPeople{c: c, r: r, plane: plane, gate: pending}
}

var (
	// alicePerson is alice as a person: not acting as the admin.
	alicePerson = command.By{Person: "alice"}
	// aliceAdmin is alice acting as the admin.
	aliceAdmin = command.By{Person: "alice", Operator: true}
)

// A person reaches only their own agents, through every chat operation, under
// a matrix that would let them reach all (#1142); the admin reaches the same
// agent through each. Where the admin is still refused, it is for a rule of the
// operation itself (a channel that follows only its owner's agents), never as
// an agent out of reach.
func TestAPersonIsRefusedAnotherPersonsAgentByEveryChatOperation(t *testing.T) {
	ctx := context.Background()
	notReached := func(t *testing.T, err error) {
		t.Helper()
		require.Error(t, err)
		assert.ErrorIs(t, err, apitypes.ErrNotFound)
		assert.Equal(t, `no agent "wasp"`, err.Error(), "answered as an agent that does not exist")
	}
	reached := func(t *testing.T, err error) {
		t.Helper()
		if err != nil {
			assert.NotEqual(t, `no agent "wasp"`, err.Error(), "the admin reaches the agent")
		}
	}

	t.Run("agents", func(t *testing.T) {
		n := newTwoPeople(t)
		names := func(by command.By) []string {
			got, err := n.c.Agents(ctx, by)
			require.NoError(t, err)
			var out []string
			for _, a := range got {
				out = append(out, a.Name)
			}
			return out
		}
		assert.ElementsMatch(t, []string{"bee", "ant"}, names(alicePerson), "her own agents only")
		assert.ElementsMatch(t, []string{"bee", "ant", "wasp"}, names(aliceAdmin))
	})

	t.Run("stream", func(t *testing.T) {
		n := newTwoPeople(t)
		notReached(t, n.c.SetStream(ctx, alicePerson, "wasp", "local", 2))
		require.NoError(t, n.c.SetStream(ctx, alicePerson, "ant", "local", 2), "her own agent, to her own channel")
		err := n.c.SetStream(ctx, aliceAdmin, "wasp", "local", 2)
		reached(t, err)
		assert.ErrorContains(t, err, `agent "wasp" is bob's`, "refused by the channel's rule, not as unknown")
	})

	t.Run("view", func(t *testing.T) {
		n := newTwoPeople(t)
		require.NoError(t, n.c.SetStream(ctx, command.By{Person: "bob"}, "wasp", "chat", 2))
		notReached(t, n.c.View(ctx, alicePerson, "wasp", "pause"))
		require.NoError(t, n.c.View(ctx, aliceAdmin, "wasp", "pause"))
		require.NoError(t, n.c.View(ctx, aliceAdmin, "wasp", "resume"))
	})

	t.Run("bindings", func(t *testing.T) {
		n := newTwoPeople(t)
		_, err := n.c.Bind(ctx, command.By{Person: "bob"}, command.Binding{Agent: "wasp", To: "private:bob"})
		require.NoError(t, err)
		_, err = n.c.Bindings(ctx, alicePerson, "wasp")
		notReached(t, err)
		all, err := n.c.Bindings(ctx, alicePerson, "")
		require.NoError(t, err)
		assert.Empty(t, all, "nothing of bob's is listed to her")
		list, err := n.c.Bindings(ctx, aliceAdmin, "wasp")
		require.NoError(t, err)
		assert.Len(t, list, 1)
	})

	t.Run("bind", func(t *testing.T) {
		n := newTwoPeople(t)
		_, err := n.c.Bind(ctx, alicePerson, command.Binding{Agent: "wasp", To: "channel:local"})
		notReached(t, err)
		_, err = n.c.Bind(ctx, alicePerson, command.Binding{Agent: "ant", To: "channel:local"})
		require.NoError(t, err, "her own agent, to her own channel")
		_, err = n.c.Bind(ctx, aliceAdmin, command.Binding{Agent: "wasp", To: "channel:local"})
		reached(t, err)
		require.ErrorIs(t, err, apitypes.ErrBadRequest)
		assert.Equal(t, `channel:local is alice's and agent "wasp" is bob's: a destination follows only its owner's own agents`, err.Error(),
			"refused by the destination's owner rule, not as unknown")
	})

	t.Run("unbind", func(t *testing.T) {
		n := newTwoPeople(t)
		_, err := n.c.Unbind(ctx, alicePerson, command.Binding{Agent: "wasp", To: "channel:local"})
		notReached(t, err)
		_, err = n.c.Unbind(ctx, aliceAdmin, command.Binding{Agent: "wasp", To: "channel:local"})
		reached(t, err)
		require.ErrorIs(t, err, apitypes.ErrNotFound)
		assert.Equal(t, `agent "wasp" has no stdout binding to channel:local`, err.Error(),
			"the admin reaches the agent and finds no such binding of it")
	})

	t.Run("kill", func(t *testing.T) {
		n := newTwoPeople(t)
		_, err := n.c.Kill(ctx, alicePerson, "wasp", false)
		require.ErrorIs(t, err, apitypes.ErrNotFound)
		assert.Empty(t, n.plane.killed, "her request stops before the control plane")
		_, err = n.c.Kill(ctx, aliceAdmin, "wasp", false)
		require.ErrorIs(t, err, errPlaneReached)
		assert.Equal(t, []string{"wasp"}, n.plane.killed, "the admin's reaches it")
	})

	// The bug of #1142: the file command checked the matrix only, so a person
	// the matrix lets route to another person's agent could read its files.
	t.Run("file", func(t *testing.T) {
		n := newTwoPeople(t)
		_, err := n.c.File(ctx, alicePerson, "wasp", "notes/a.md")
		require.Error(t, err)
		assert.Equal(t, `no file "notes/a.md" for agent "wasp" that you may have`, err.Error())
		f, err := n.c.File(ctx, alicePerson, "ant", "notes/a.md")
		require.NoError(t, err, "her own agent's file")
		assert.Equal(t, "ant's note", string(f.Data))
		f, err = n.c.File(ctx, aliceAdmin, "wasp", "notes/a.md")
		require.NoError(t, err)
		assert.Equal(t, "wasp's note", string(f.Data))
		_, err = n.c.File(ctx, command.By{}, "wasp", "notes/a.md")
		assert.Error(t, err, "no one known reaches no file")
	})

	t.Run("browser", func(t *testing.T) {
		n := newTwoPeople(t)
		_, err := n.c.BrowserLink(ctx, alicePerson, "wasp")
		require.Error(t, err)
		assert.Contains(t, err.Error(), `no browser of agent "wasp" to show you`)
		_, err = n.c.BrowserLink(ctx, alicePerson, "ant")
		require.NoError(t, err)
		l, err := n.c.BrowserLink(ctx, aliceAdmin, "wasp")
		require.NoError(t, err)
		assert.Equal(t, "http://view.example/wasp", l.URL)
	})

	t.Run("mode", func(t *testing.T) {
		n := newTwoPeople(t)
		for _, agent := range []string{"wasp", "ant"} {
			_, err := n.c.Mode(ctx, alicePerson, agent, "")
			require.ErrorIs(t, err, apitypes.ErrForbidden, "modes are node policy, the admin's alone: %s", agent)
			_, err = n.c.Mode(ctx, alicePerson, agent, "auto")
			require.ErrorIs(t, err, apitypes.ErrForbidden, agent)
		}
		m, err := n.c.Mode(ctx, aliceAdmin, "wasp", "auto")
		require.NoError(t, err)
		assert.Equal(t, "auto", m.Set)
	})

	t.Run("choose", func(t *testing.T) {
		n := newTwoPeople(t)
		require.ErrorIs(t, n.c.Choose(ctx, alicePerson, "m1", "1"), apitypes.ErrForbidden, "menus are the admin's alone")
		err := n.c.Choose(ctx, aliceAdmin, "m1", "1")
		require.ErrorIs(t, err, apitypes.ErrNotFound, "the admin reaches the menus: there is none waiting")
	})

	t.Run("decide", func(t *testing.T) {
		n := newTwoPeople(t)
		asked := make(chan gate.Answer, 1)
		go func() {
			a, _ := n.gate.Ask(ctx, gate.Request{Agent: "wasp", Tool: "Bash"}, "")
			asked <- a
		}()
		require.Eventually(t, func() bool { return len(n.gate.List()) == 1 }, time.Second, time.Millisecond)
		id := n.gate.List()[0].ID
		require.ErrorIs(t, n.c.Decide(ctx, alicePerson, id, "allow", ""), gate.ErrNoSuchQuestion, "bob's agent's question is unknown to her")
		require.NoError(t, n.c.Decide(ctx, aliceAdmin, id, "allow", ""))
		a := <-asked
		assert.True(t, a.Allow)
		assert.Equal(t, access.Operator, a.By)
	})
}
