package daemon

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/chatapi"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/defaultagent"
	"github.com/yaad-index/personal-agent-orchestrator/internal/reach"
)

// ownedSetup is two channels of alice's and one of bob's, and agents of
// alice's, of bob's and of no one's.
func ownedSetup(t *testing.T) (defaultsAPI, *defaultagent.Store) {
	t.Helper()
	store, err := defaultagent.Open(filepath.Join(t.TempDir(), "d.json"))
	require.NoError(t, err)
	users := map[string]string{"ana": "alice", "ari": "alice", "bo": "bob", "nobody": ""}
	resolve := func(tg core.Target) ([]core.Profile, error) {
		u, ok := users[tg.Value]
		if !ok {
			return nil, core.ErrNoMatch
		}
		return []core.Profile{{Name: tg.Value, User: u}}, nil
	}
	chs := []config.Channel{
		{Name: "a1", Owner: "alice", Target: config.TargetPrivate},
		{Name: "a2", Owner: "alice", Target: "-5", Groups: []config.Group{{ID: "-5", Name: "crew", Members: config.MembersOperators}}},
		{Name: "b1", Owner: "bob", Target: config.TargetPrivate},
	}
	a := newDefaultsAPI(store, chs, resolve)
	// set at the operator surface, by the node's owner alice
	a.by, a.auth = chatapi.By{Person: "alice", Operator: true}, allowAll{}
	return a, store
}

// asBob is a as bob sets defaults, who owns b1 and reaches every agent.
func asBob(a defaultsAPI) defaultsAPI {
	a.by = chatapi.By{Person: "bob"}
	return a
}

// allowAll reaches everything.
type allowAll struct{}

func (allowAll) Allow(access.Subject, access.Action, access.Resource) bool { return true }

// Only a channel's owner sets its agent, the operator included, and only to an
// agent they reach (ADR-0128 points 2 and 3).
func TestOnlyAChannelsOwnerSetsItsDefaultToAnAgentTheyReach(t *testing.T) {
	a, store := ownedSetup(t)
	ctx := context.Background()
	_, missing := a.SetDefault(ctx, "zz", "bo")
	_, err := a.SetDefault(ctx, "b1", "bo")
	assert.ErrorIs(t, err, apitypes.ErrNotFound)
	assert.Equal(t, strings.ReplaceAll(missing.Error(), "zz", "b1"), err.Error(), "the operator on bob's channel: refused as one that does not exist")
	_, ok := store.Get("b1")
	assert.False(t, ok, "and nothing is set")

	_, err = asBob(a).SetDefault(ctx, "b1", "bo")
	require.NoError(t, err)
	_, err = a.ClearDefault(ctx, "b1")
	assert.ErrorIs(t, err, apitypes.ErrNotFound, "nor does the operator clear it")
	got, _ := store.Get("b1")
	assert.Equal(t, "bo", got)

	nobody := a
	nobody.by = chatapi.By{Operator: true}
	_, err = nobody.SetDefault(ctx, "a1", "ana")
	assert.ErrorIs(t, err, reach.ErrNoPerson, "a caller with no identity")

	outOfReach := a
	outOfReach.auth = access.Matrix{} // granted nothing
	_, err = outOfReach.SetDefault(ctx, "a1", "ana")
	assert.ErrorIs(t, err, apitypes.ErrNotFound)
	assert.Equal(t, `no agent "ana"`, err.Error(), "an agent of alice's she does not reach is unknown to her")
}

func TestAChannelsAgentBelongsToItsOwner(t *testing.T) {
	a, _ := ownedSetup(t)
	ctx := context.Background()
	_, err := a.SetDefault(ctx, "a1", "bo")
	assert.ErrorIs(t, err, apitypes.ErrBadRequest)
	assert.ErrorContains(t, err, `channel "a1" is alice's and agent "bo" is bob's`)
	_, err = a.SetDefault(ctx, "a1", "nobody")
	assert.ErrorIs(t, err, apitypes.ErrBadRequest)
	assert.ErrorContains(t, err, `agent "nobody" belongs to no user`)
	_, err = a.SetDefault(ctx, "group:crew", "bo")
	assert.ErrorIs(t, err, apitypes.ErrBadRequest, "a group's default is its channel's agent too")

	_, err = a.SetDefault(ctx, "a1", "ana")
	require.NoError(t, err)
	_, err = asBob(a).SetDefault(ctx, "b1", "bo")
	require.NoError(t, err)
}

func TestAnAgentMovedToAnotherChannelLeavesItsFirst(t *testing.T) {
	a, _ := ownedSetup(t)
	ctx := context.Background()
	_, err := a.SetDefault(ctx, "a1", "ana")
	require.NoError(t, err)
	ch, err := a.SetDefault(ctx, "a2", "ana")
	require.NoError(t, err)
	assert.Equal(t, "a1", ch.Left, "an agent has one channel: it leaves the first")
	_, ok := a.Get("a1")
	assert.False(t, ok)
}

func TestAStoredDefaultOfAnotherOwnersAgentHasNoEffect(t *testing.T) {
	a, store := ownedSetup(t)
	_, err := store.Set("a1", "bo")
	require.NoError(t, err)
	_, ok := a.Get("a1")
	assert.False(t, ok, "kept in the store, it routes nothing")
	_, err = store.Set("b1", "bo")
	require.NoError(t, err)
	agent, ok := a.Get("b1")
	assert.True(t, ok, "on its owner's channel it does")
	assert.Equal(t, "bo", agent)
}

func TestALaunchAnswersOnlyOnAChatChannelOfItsUsers(t *testing.T) {
	a, _ := ownedSetup(t)
	ok, err := a.MayAnswer("local", "alice", false)
	require.NoError(t, err)
	assert.False(t, ok, "the local channel has no default agent")

	ok, err = a.MayAnswer("a1", "alice", false)
	require.NoError(t, err)
	assert.True(t, ok)

	_, err = a.MayAnswer("b1", "alice", false)
	assert.ErrorContains(t, err, `channel "b1" is bob's`)
	assert.ErrorContains(t, err, "launch it as bob's")
}

func TestALaunchOntoAChannelWithAnAgentNeedsTakeOver(t *testing.T) {
	a, _ := ownedSetup(t)
	_, err := a.SetDefault(context.Background(), "a1", "ana")
	require.NoError(t, err)
	_, err = a.MayAnswer("a1", "alice", false)
	assert.ErrorContains(t, err, `channel "a1" already has agent "ana"`)
	assert.ErrorContains(t, err, "--take-over")
	_, err = a.Answer("a1", "tmp", false)
	assert.Error(t, err, "Answer checks again")

	ok, err := a.MayAnswer("a1", "alice", true)
	require.NoError(t, err)
	assert.True(t, ok)
	prev, err := a.Answer("a1", "tmp", true)
	require.NoError(t, err)
	assert.Equal(t, "ana", prev)
	a.Release("a1", "tmp")
	got, _ := a.store.Get("a1")
	assert.Equal(t, "ana", got)
}

func TestAChannelTakenByAnAgentGoneAcrossARestartGoesBack(t *testing.T) {
	a, store := ownedSetup(t)
	_, err := a.SetDefault(context.Background(), "a1", "ana")
	require.NoError(t, err)
	// tmp is no agent the node has: it did not outlive the restart
	_, err = store.Take("a1", "tmp", true)
	require.NoError(t, err)
	_, err = store.Take("a2", "ari", true)
	require.NoError(t, err)

	a.releaseGone()
	got, _ := store.Get("a1")
	assert.Equal(t, "ana", got)
	got, _ = store.Get("a2")
	assert.Equal(t, "ari", got, "an agent that is still here keeps the channel")
}

func TestAFreeChannelTakenByAnAgentGoneAcrossARestartIsLeftWithNone(t *testing.T) {
	a, store := ownedSetup(t)
	// tmp took a1 when it had no agent, and did not outlive the restart
	_, err := a.Answer("a1", "tmp", false)
	require.NoError(t, err)
	a.releaseGone()
	_, ok := store.Get("a1")
	assert.False(t, ok, "a default naming a gone launched agent is not left behind")
	assert.Empty(t, store.Document().Displaced)
}

func TestADefaultNamingNoAgentOfTheNodeIsClearedAsItStarts(t *testing.T) {
	a, store := ownedSetup(t)
	// written with no record of the launch that set it, as before every take
	// recorded its hold: the node cannot tell it from any agent it lacks
	_, err := store.Set("a1", "ghost")
	require.NoError(t, err)
	_, err = asBob(a).SetDefault(context.Background(), "b1", "bo")
	require.NoError(t, err)
	a.releaseGone()
	_, ok := store.Get("a1")
	assert.False(t, ok, "it routed to no one, and is gone")
	got, _ := store.Get("b1")
	assert.Equal(t, "bo", got, "a default naming an agent the node has is kept")
}
