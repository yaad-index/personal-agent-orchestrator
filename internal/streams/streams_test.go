package streams

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/reach"
)

// allowEvery lets everyone do everything: a refusal comes from the feature.
type allowEvery struct{}

func (allowEvery) Allow(access.Subject, access.Action, access.Resource) bool { return true }

// call is one call the feature made to the mechanism.
type call struct {
	op       string
	agent    string
	instance uint64
	channel  string
	viewer   string
}

// fakeControl is a stream mechanism that records what it is asked to do.
type fakeControl struct {
	bound    map[string]string
	instance map[string]uint64
	viewedBy map[string]string
	oneOff   error
	calls    []call
}

func (f *fakeControl) Bound(agent string) (string, bool) {
	ch, ok := f.bound[agent]
	return ch, ok
}

func (f *fakeControl) OneOffOutput(string, string, string) error { return f.oneOff }

func (f *fakeControl) Instance(agent string) (uint64, bool) {
	i, ok := f.instance[agent]
	return i, ok
}

func (f *fakeControl) SetStream(agent string, instance uint64, channel string, _ int, by string) error {
	f.calls = append(f.calls, call{op: "set", agent: agent, instance: instance, channel: channel, viewer: by})
	return nil
}

func (f *fakeControl) ViewedBy(agent string) string { return f.viewedBy[agent] }

func (f *fakeControl) Pause(agent string, instance uint64, viewer string) error {
	f.calls = append(f.calls, call{op: "pause", agent: agent, instance: instance, viewer: viewer})
	return nil
}

func (f *fakeControl) Resume(_ context.Context, agent string, instance uint64, viewer string) error {
	f.calls = append(f.calls, call{op: "resume", agent: agent, instance: instance, viewer: viewer})
	return nil
}

func (f *fakeControl) Backtrack(_ context.Context, agent string, instance uint64, viewer string, _, _ int) error {
	f.calls = append(f.calls, call{op: "backtrack", agent: agent, instance: instance, viewer: viewer})
	return nil
}

func (f *fakeControl) Watch(context.Context, access.Subject, core.Profile, int, int, func(), func(apitypes.WatchLineJSON) error) error {
	return nil
}

// node is alice's node: her agent ant and bob's agent wasp, local her
// channel and chat bob's.
func node() (Service, *fakeControl) {
	ctl := &fakeControl{instance: map[string]uint64{"ant": 1, "wasp": 2}, bound: map[string]string{}, viewedBy: map[string]string{}}
	users := map[string]string{"ant": "alice", "wasp": "bob"}
	return Service{
		Agents: reach.Agents{Auth: allowEvery{}, Lookup: func(n string) (core.Profile, core.State, bool) {
			u, ok := users[n]
			return core.Profile{Name: n, User: u}, core.Running, ok
		}},
		Control: ctl,
		Owners:  reach.Owners{Channels: []config.Channel{{Name: "chat", Owner: "bob"}}, Node: "alice"},
	}, ctl
}

func TestAPersonBindsTheirOwnAgentOnlyToAChannelTheyOwn(t *testing.T) {
	s, ctl := node()
	ctx := context.Background()

	err := s.SetStream(ctx, reach.Person("alice"), "ant", "chat", 2)
	require.Error(t, err, "chat is bob's")
	assert.Equal(t, `no channel "chat"`, err.Error(), "answered as a channel that does not exist")
	assert.ErrorIs(t, err, apitypes.ErrBadRequest)

	require.NoError(t, s.SetStream(ctx, reach.Person("alice"), "ant", "local", 2))
	assert.Equal(t, []call{{op: "set", agent: "ant", instance: 1, channel: "local", viewer: access.Person("alice").String()}}, ctl.calls,
		"bound with the instance taken for the agent decided on")

	ctl.calls = nil
	assert.ErrorIs(t, s.SetStream(ctx, reach.Person("alice"), "wasp", "local", 2), apitypes.ErrNotFound, "bob's agent is not hers to bind")
	assert.ErrorIs(t, s.SetStream(ctx, reach.Admin, "wasp", "local", 2), apitypes.ErrBadRequest, "her channel follows only her own agents")
	assert.ErrorIs(t, s.SetStream(ctx, reach.Caller{}, "ant", "local", 2), reach.ErrNoPerson)
	assert.Empty(t, ctl.calls)
}

func TestClearingAStreamThatFollowsNoChannelIsAllowedAndOneThatFollowsAnotherPersonsIsNot(t *testing.T) {
	s, ctl := node()
	ctx := context.Background()

	require.NoError(t, s.SetStream(ctx, reach.Person("alice"), "ant", "", 0), "nothing bound: nothing to own")
	assert.Equal(t, []call{{op: "set", agent: "ant", instance: 1, viewer: access.Person("alice").String()}}, ctl.calls)

	ctl.calls = nil
	ctl.bound["ant"] = "chat"
	err := s.SetStream(ctx, reach.Person("alice"), "ant", "", 0)
	require.Error(t, err)
	assert.Equal(t, `no channel "chat"`, err.Error(), "she does not own the channel it follows")
	assert.Empty(t, ctl.calls)
}

func TestAOneOffAgentsOutputIsRefusedWhereItsTaskMayNotSendIt(t *testing.T) {
	s, ctl := node()
	ctl.oneOff = errors.New("no channel \"local\"")
	err := s.SetStream(context.Background(), reach.Person("alice"), "ant", "local", 2)
	require.ErrorIs(t, err, apitypes.ErrBadRequest)
	assert.Contains(t, err.Error(), `no channel "local"`)
	assert.Empty(t, ctl.calls)
}

func TestAStreamOfAnAgentNotRegisteredIsRefusedBeforeItIsChecked(t *testing.T) {
	s, ctl := node()
	delete(ctl.instance, "ant")
	err := s.SetStream(context.Background(), reach.Admin, "ant", "local", 2)
	require.ErrorIs(t, err, apitypes.ErrNotFound)
	assert.Equal(t, `no agent "ant"`, err.Error())
	assert.ErrorIs(t, s.View(context.Background(), reach.Admin, "ant", "pause", 0, 0), apitypes.ErrNotFound)
	assert.Empty(t, ctl.calls)
}

func TestAViewIsControlledForTheViewerWhoseBindingItIs(t *testing.T) {
	alice, bob := access.Person("alice").String(), access.Person("bob").String()
	for _, tc := range []struct {
		name     string
		caller   reach.Caller
		viewedBy string
		want     string
	}{
		{"a person controls their own binding", reach.Person("alice"), alice, alice},
		{"a person controls one the operator saved for them", reach.Person("alice"), "operator", "operator"},
		{"a person does not act as another person who saved it", reach.Person("alice"), bob, alice},
		{"the operator controls a person's binding", reach.Admin, alice, alice},
		{"the operator controls its own", reach.Admin, "operator", "operator"},
		{"an unset binding is the caller's", reach.Admin, "", "operator"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, ctl := node()
			ctl.bound["ant"] = "local"
			ctl.viewedBy["ant"] = tc.viewedBy
			require.NoError(t, s.View(context.Background(), tc.caller, "ant", "pause", 0, 0))
			assert.Equal(t, []call{{op: "pause", agent: "ant", instance: 1, viewer: tc.want}}, ctl.calls)
		})
	}
}

func TestAPersonControlsAViewOnlyOfTheirOwnAgentBoundToTheirOwnChannel(t *testing.T) {
	s, ctl := node()
	ctx := context.Background()

	err := s.View(ctx, reach.Person("alice"), "ant", "pause", 0, 0)
	require.ErrorIs(t, err, apitypes.ErrNotFound, "ant follows no channel")
	assert.Contains(t, err.Error(), "follows no channel of yours")

	ctl.bound["ant"] = "chat"
	require.ErrorIs(t, s.View(ctx, reach.Person("alice"), "ant", "pause", 0, 0), apitypes.ErrNotFound, "ant follows bob's channel")

	ctl.bound["wasp"] = "local"
	err = s.View(ctx, reach.Person("alice"), "wasp", "pause", 0, 0)
	require.ErrorIs(t, err, apitypes.ErrNotFound)
	assert.Equal(t, `no agent "wasp"`, err.Error(), "bob's agent is not hers, wherever it is bound")
	assert.Empty(t, ctl.calls)

	ctl.bound["ant"] = "local"
	for _, action := range []string{"pause", "resume", "backtrack"} {
		require.NoError(t, s.View(ctx, reach.Person("alice"), "ant", action, 2, 0), action)
	}
	assert.Equal(t, []string{"pause", "resume", "backtrack"}, []string{ctl.calls[0].op, ctl.calls[1].op, ctl.calls[2].op})
}

func TestABadViewActionIsRefused(t *testing.T) {
	s, ctl := node()
	err := s.View(context.Background(), reach.Admin, "ant", "rewind", 0, 0)
	require.ErrorIs(t, err, apitypes.ErrBadRequest)
	assert.Contains(t, err.Error(), `not "rewind"`)
	assert.Empty(t, ctl.calls)
}
