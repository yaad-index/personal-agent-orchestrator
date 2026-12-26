package registry

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

func TestAddAndLookup(t *testing.T) {
	r := New()
	require.NoError(t, r.Add(core.Profile{Name: "a", Tags: []string{"x"}}))

	p, st, ok := r.Lookup("a")
	require.True(t, ok)
	assert.Equal(t, "a", p.Name)
	assert.Equal(t, core.Stopped, st)

	_, _, ok = r.Lookup("missing")
	assert.False(t, ok)
}

func TestAddRejectsDuplicate(t *testing.T) {
	r := New()
	require.NoError(t, r.Add(core.Profile{Name: "a"}))
	assert.Error(t, r.Add(core.Profile{Name: "a"}))
}

func TestAddCopiesTags(t *testing.T) {
	r := New()
	tags := []string{"x"}
	require.NoError(t, r.Add(core.Profile{Name: "a", Tags: tags}))
	tags[0] = "mutated"

	p, _, _ := r.Lookup("a")
	assert.Equal(t, []string{"x"}, p.Tags)
}

func TestByTagOrderedByName(t *testing.T) {
	r := New()
	require.NoError(t, r.Add(core.Profile{Name: "b", Tags: []string{"x"}}))
	require.NoError(t, r.Add(core.Profile{Name: "a", Tags: []string{"x", "y"}}))
	require.NoError(t, r.Add(core.Profile{Name: "c", Tags: []string{"y"}}))

	var names []string
	for _, p := range r.ByTag("x") {
		names = append(names, p.Name)
	}
	assert.Equal(t, []string{"a", "b"}, names)
	assert.Empty(t, r.ByTag("none"))
}

func TestSetState(t *testing.T) {
	r := New()
	require.NoError(t, r.Add(core.Profile{Name: "a"}))
	require.NoError(t, r.SetState("a", core.Running))

	_, st, _ := r.Lookup("a")
	assert.Equal(t, core.Running, st)
	assert.Error(t, r.SetState("missing", core.Running))
}

func TestAStaleMarkHoldsUntilTheLinkIsNewOrTheStateChanges(t *testing.T) {
	r := New()
	require.NoError(t, r.Add(core.Profile{Name: "a"}))
	require.NoError(t, r.Add(core.Profile{Name: "b"}))
	assert.False(t, r.Stale("a"), "no agent starts stale")

	r.MarkStale("a")
	r.MarkStale("missing")
	assert.True(t, r.Stale("a"))
	assert.False(t, r.Stale("b"), "the mark is the agent's own")
	assert.False(t, r.Stale("missing"))
	all := r.All()
	assert.True(t, all[0].Stale, "a snapshot carries it")
	assert.False(t, all[1].Stale)

	assert.True(t, r.ClearStale("a"), "cleared, and it was set")
	assert.False(t, r.Stale("a"))
	assert.False(t, r.ClearStale("a"), "nothing left to clear")
	assert.False(t, r.ClearStale("missing"))

	for _, s := range []core.State{core.Running, core.Stopped} {
		r.MarkStale("a")
		require.NoError(t, r.SetState("a", s))
		assert.False(t, r.Stale("a"), "an agent pao starts or stops has no old link: %v", s)
	}
}

func TestAddTempAndRemove(t *testing.T) {
	r := New()
	require.NoError(t, r.Add(core.Profile{Name: "static"}))
	created := time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)
	require.NoError(t, r.AddTemp(core.Profile{Name: "tmp", Tags: []string{"x"}}, TempInfo{Created: created, Channel: "local", Profile: "r"}))

	_, _, ok := r.Lookup("tmp")
	require.True(t, ok, "a temporary agent is a first-class registered agent")
	assert.Len(t, r.ByTag("x"), 1, "and is addressable by tag")

	require.NoError(t, r.Remove("tmp"))
	_, _, ok = r.Lookup("tmp")
	assert.False(t, ok)
	assert.Empty(t, r.ByTag("x"))
}

func TestAddTempRejectsAnyNameCollision(t *testing.T) {
	r := New()
	require.NoError(t, r.Add(core.Profile{Name: "static"}))
	require.NoError(t, r.AddTemp(core.Profile{Name: "tmp"}, TempInfo{}))
	assert.Error(t, r.AddTemp(core.Profile{Name: "static"}, TempInfo{}), "over a configured agent")
	assert.Error(t, r.AddTemp(core.Profile{Name: "tmp"}, TempInfo{}), "over another temporary agent")
	assert.Error(t, r.Add(core.Profile{Name: "tmp"}), "a configured agent over a temporary one")
}

func TestRemoveNeverRemovesAConfiguredAgent(t *testing.T) {
	r := New()
	require.NoError(t, r.Add(core.Profile{Name: "static"}))
	err := r.Remove("static")
	require.ErrorIs(t, err, ErrNotTemporary)
	_, _, ok := r.Lookup("static")
	assert.True(t, ok)

	assert.Error(t, r.Remove("missing"))
}

func TestTempsListsOnlyTemporaryAgentsByName(t *testing.T) {
	r := New()
	require.NoError(t, r.Add(core.Profile{Name: "static"}))
	require.NoError(t, r.AddTemp(core.Profile{Name: "b"}, TempInfo{Channel: "local"}))
	require.NoError(t, r.AddTemp(core.Profile{Name: "a"}, TempInfo{Profile: "r"}))

	got := r.Temps()
	require.Len(t, got, 2)
	assert.Equal(t, "a", got[0].Profile.Name)
	assert.Equal(t, "r", got[0].Info.Profile)
	assert.Equal(t, "b", got[1].Profile.Name)
	assert.Equal(t, "local", got[1].Info.Channel)
}

func TestFlagUnusedNeedsAgeAndNoMessage(t *testing.T) {
	created := time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)
	th := Thresholds{UnusedAfter: 10 * time.Minute, IdleAfter: 30 * time.Minute}
	r := New()
	require.NoError(t, r.AddTemp(core.Profile{Name: "t"}, TempInfo{Created: created}))
	v := r.Temps()[0]

	assert.Equal(t, FlagActive, v.Flag(created.Add(9*time.Minute), th), "young agent is not yet unused")
	assert.Equal(t, FlagUnused, v.Flag(created.Add(10*time.Minute), th))
	assert.Equal(t, FlagUnused, v.Flag(created.Add(5*time.Hour), th), "never given a message stays unused, never idle")
}

func TestFlagIdleOnlyAfterUse(t *testing.T) {
	created := time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)
	th := Thresholds{UnusedAfter: 10 * time.Minute, IdleAfter: 30 * time.Minute}
	r := New()
	require.NoError(t, r.AddTemp(core.Profile{Name: "t"}, TempInfo{Created: created}))
	r.Touch("t", created.Add(5*time.Minute), true)
	v := r.Temps()[0]

	assert.Equal(t, FlagActive, v.Flag(created.Add(34*time.Minute), th))
	assert.Equal(t, FlagIdle, v.Flag(created.Add(35*time.Minute), th), "quiet for IdleAfter since the last activity")
	assert.Equal(t, FlagActive, v.Flag(created.Add(20*time.Minute), th), "a used agent past UnusedAfter is not unused")
}

func TestOutputIsActivityButNotUse(t *testing.T) {
	created := time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)
	th := Thresholds{UnusedAfter: 10 * time.Minute, IdleAfter: 30 * time.Minute}
	r := New()
	require.NoError(t, r.AddTemp(core.Profile{Name: "t"}, TempInfo{Created: created}))
	r.Touch("t", created.Add(time.Minute), false)
	v := r.Temps()[0]

	assert.False(t, v.Received, "output alone is not a message having reached the agent")
	assert.Equal(t, FlagUnused, v.Flag(created.Add(11*time.Minute), th))
}

func TestTouchNeverMovesActivityBackwards(t *testing.T) {
	created := time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)
	r := New()
	require.NoError(t, r.AddTemp(core.Profile{Name: "t"}, TempInfo{Created: created}))
	r.Touch("t", created.Add(10*time.Minute), true)
	r.Touch("t", created.Add(2*time.Minute), true)
	assert.Equal(t, created.Add(10*time.Minute), r.Temps()[0].LastActivity)
}

func TestTouchOnRemovedOrUnknownAgentIsNoop(t *testing.T) {
	r := New()
	require.NoError(t, r.AddTemp(core.Profile{Name: "t"}, TempInfo{}))
	require.NoError(t, r.Remove("t"))
	assert.NotPanics(t, func() { r.Touch("t", time.Now(), true); r.Touch("nope", time.Now(), false) })
	_, _, ok := r.Lookup("t")
	assert.False(t, ok, "a late touch does not resurrect it")
}

func TestZeroThresholdsNeverFlag(t *testing.T) {
	created := time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)
	r := New()
	require.NoError(t, r.AddTemp(core.Profile{Name: "t"}, TempInfo{Created: created}))
	v := r.Temps()[0]
	assert.Equal(t, FlagActive, v.Flag(created.Add(1000*time.Hour), Thresholds{}))
}

func TestTempOfFindsOnlyTemporaryAgents(t *testing.T) {
	r := New()
	require.NoError(t, r.Add(core.Profile{Name: "static"}))
	require.NoError(t, r.AddTemp(core.Profile{Name: "tmp", Tags: []string{"x"}}, TempInfo{Channel: "local", Profile: "r"}))

	v, ok := r.TempOf("tmp")
	require.True(t, ok)
	assert.Equal(t, "local", v.Info.Channel)
	v.Profile.Tags[0] = "mutated"
	again, _ := r.TempOf("tmp")
	assert.Equal(t, []string{"x"}, again.Profile.Tags, "a snapshot does not alias the registry")

	_, ok = r.TempOf("static")
	assert.False(t, ok, "a configured agent is not a temporary one")
	_, ok = r.TempOf("missing")
	assert.False(t, ok)
}

func TestAllListsEveryAgentByNameWithTempDetail(t *testing.T) {
	r := New()
	require.NoError(t, r.Add(core.Profile{Name: "b", Tags: []string{"x"}}))
	require.NoError(t, r.AddTemp(core.Profile{Name: "a"}, TempInfo{Channel: "local", Profile: "r"}))
	require.NoError(t, r.SetState("b", core.Running))

	got := r.All()
	require.Len(t, got, 2)
	assert.Equal(t, "a", got[0].Profile.Name)
	require.NotNil(t, got[0].Temp)
	assert.Equal(t, "r", got[0].Temp.Info.Profile)
	assert.Equal(t, "b", got[1].Profile.Name)
	assert.Nil(t, got[1].Temp, "a configured agent has no temporary detail")
	assert.Equal(t, core.Running, got[1].State)

	got[1].Profile.Tags[0] = "mutated"
	assert.Equal(t, []string{"x"}, r.All()[1].Profile.Tags, "a snapshot does not alias the registry")
	assert.Empty(t, New().All())
}

func TestAStoppedConfiguredAgentsProfileIsReplaced(t *testing.T) {
	r := New()
	require.NoError(t, r.Add(core.Profile{Name: "a", Tags: []string{"old"}}))
	tags := []string{"new"}
	require.NoError(t, r.Replace(core.Profile{Name: "a", Tags: tags}))
	p, state, ok := r.Lookup("a")
	require.True(t, ok)
	assert.Equal(t, []string{"new"}, p.Tags)
	assert.Equal(t, core.Stopped, state)
	tags[0] = "changed"
	p, _, _ = r.Lookup("a")
	assert.Equal(t, []string{"new"}, p.Tags, "the registry keeps its own copy")

	require.NoError(t, r.SetState("a", core.Running))
	assert.ErrorIs(t, r.Replace(core.Profile{Name: "a"}), ErrRunning, "a running agent keeps the profile it started with")
	p, _, _ = r.Lookup("a")
	assert.Equal(t, []string{"new"}, p.Tags)

	assert.ErrorIs(t, r.Replace(core.Profile{Name: "nobody"}), ErrNotFound)
	require.NoError(t, r.AddTemp(core.Profile{Name: "t"}, TempInfo{}))
	assert.Error(t, r.Replace(core.Profile{Name: "t"}), "a temporary agent's profile is its profile's")
}

func TestSetTagsChangesARunningOrTemporaryAgentAtOnce(t *testing.T) {
	r := New()
	require.NoError(t, r.Add(core.Profile{Name: "a", Tags: []string{"x", "y"}}))
	require.NoError(t, r.SetState("a", core.Running))
	before, err := r.SetTags("a", []string{"y", "z"})
	require.NoError(t, err)
	assert.Equal(t, []string{"x", "y"}, before)
	p, st, _ := r.Lookup("a")
	assert.Equal(t, []string{"y", "z"}, p.Tags, "a running agent's tags change without a restart")
	assert.Equal(t, core.Running, st)

	require.NoError(t, r.AddTemp(core.Profile{Name: "t", Tags: []string{"temp"}}, TempInfo{Created: time.Now()}))
	_, err = r.SetTags("t", []string{"temp", "night"})
	require.NoError(t, err)
	v, ok := r.TempOf("t")
	require.True(t, ok)
	assert.Equal(t, []string{"temp", "night"}, v.Profile.Tags)

	_, err = r.SetTags("ghost", nil)
	assert.ErrorIs(t, err, ErrNotFound)

	tags := []string{"q"}
	_, err = r.SetTags("a", tags)
	require.NoError(t, err)
	tags[0] = "changed"
	p, _, _ = r.Lookup("a")
	assert.Equal(t, []string{"q"}, p.Tags, "the registry keeps its own copy")
}

func TestAnAgentIsCallingUntilEachCallsResultComesBack(t *testing.T) {
	r := New()
	require.NoError(t, r.AddTemp(core.Profile{Name: "t"}, TempInfo{}))
	assert.False(t, r.Calling("t"))
	r.CallStarted("t", "c1")
	r.CallStarted("t", "c2")
	r.CallStarted("t", "")
	assert.True(t, r.Calling("t"))
	r.CallEnded("t", "c1")
	assert.True(t, r.Calling("t"), "one call still runs")
	r.CallEnded("t", "c2")
	assert.False(t, r.Calling("t"), "an empty id is no call")
	r.CallEnded("t", "unknown")
	assert.False(t, r.Calling("t"))
	assert.NotPanics(t, func() { r.CallStarted("nope", "c"); r.CallEnded("nope", "c") })
	assert.False(t, r.Calling("nope"))
}

func TestRecoveredSetsTheCallsStillRunningAndTheLastWrite(t *testing.T) {
	r := New()
	created := time.Date(2026, 12, 23, 8, 0, 0, 0, time.UTC)
	require.NoError(t, r.AddTemp(core.Profile{Name: "a"}, TempInfo{Created: created}))
	assert.False(t, r.ActivityKnown("a"), "not read up yet")
	r.CallStarted("a", "stale")

	r.Recovered("a", []string{"c1", ""}, created.Add(time.Hour))
	assert.True(t, r.ActivityKnown("a"))
	assert.True(t, r.Calling("a"))
	r.CallEnded("a", "c1")
	assert.False(t, r.Calling("a"), "what the transcript holds replaces what was noted before")
	at, _ := r.LastActive("a")
	assert.Equal(t, created.Add(time.Hour), at)

	r.Recovered("a", nil, created)
	at, _ = r.LastActive("a")
	assert.Equal(t, created.Add(time.Hour), at, "an older write moves nothing back")

	r.Recovered("gone", nil, created)
	assert.False(t, r.ActivityKnown("gone"))
}

func TestConfiguredActivityFollowsEachRun(t *testing.T) {
	r := New()
	require.NoError(t, r.Add(core.Profile{Name: "bee"}))
	view := func() AgentView { return r.All()[0] }
	th := DefaultThresholds
	assert.Equal(t, FlagStopped, view().Flag(time.Now(), th))
	require.NoError(t, r.SetState("bee", core.Running))
	start := view().LastActivity
	require.False(t, start.IsZero())
	r.Touch("bee", start.Add(9*time.Minute), false)
	assert.Equal(t, FlagActive, view().Flag(start.Add(10*time.Minute-time.Nanosecond), th))
	assert.Equal(t, FlagUnused, view().Flag(start.Add(10*time.Minute), th))
	r.Touch("bee", start.Add(11*time.Minute), true)
	require.NoError(t, r.SetState("bee", core.Running))
	last := start.Add(12 * time.Minute)
	r.Touch("bee", last, false)
	assert.Equal(t, last, view().LastActivity)
	assert.Equal(t, FlagActive, view().Flag(last.Add(30*time.Minute-time.Nanosecond), th))
	assert.Equal(t, FlagIdle, view().Flag(last.Add(30*time.Minute), th))
	require.NoError(t, r.SetState("bee", core.Stopped))
	assert.Equal(t, FlagStopped, view().Flag(last.Add(time.Hour), th))
	require.NoError(t, r.SetState("bee", core.Running))
	assert.Equal(t, FlagUnused, view().Flag(last.Add(time.Hour), th))
}

func TestActivitySharesThresholdsAcrossAgentKinds(t *testing.T) {
	r := New()
	require.NoError(t, r.Add(core.Profile{Name: "configured"}))
	require.NoError(t, r.SetState("configured", core.Running))
	start := r.All()[0].LastActivity
	require.NoError(t, r.AddTemp(core.Profile{Name: "temporary"}, TempInfo{Created: start}))
	th := Thresholds{UnusedAfter: time.Minute, IdleAfter: 2 * time.Minute}
	at := start.Add(time.Minute)
	assert.Equal(t, FlagStopped, r.All()[1].Flag(at, th))
	require.NoError(t, r.SetState("temporary", core.Running))
	for _, a := range r.All() {
		assert.Equal(t, FlagUnused, a.Flag(at, th))
		r.Touch(a.Profile.Name, at, true)
	}
	for _, a := range r.All() {
		assert.Equal(t, FlagActive, a.Flag(at, th))
		assert.Equal(t, FlagIdle, a.Flag(at.Add(th.IdleAfter), th))
		assert.Equal(t, FlagActive, a.Flag(at.Add(th.IdleAfter), DefaultThresholds))
	}
}

func TestAdoptedConfiguredAgentUsesQuietTime(t *testing.T) {
	r := New()
	require.NoError(t, r.Add(core.Profile{Name: "bee"}))
	require.NoError(t, r.Adopt("bee"))
	adopted := r.All()[0].LastActivity
	th := DefaultThresholds
	assert.Equal(t, FlagActive, r.All()[0].Flag(adopted.Add(th.UnusedAfter), th))
	assert.Equal(t, FlagIdle, r.All()[0].Flag(adopted.Add(th.IdleAfter), th))
	last := adopted.Add(-time.Minute)
	r.Recovered("bee", nil, last)
	v := r.All()[0]
	assert.Equal(t, last, v.LastActivity)
	assert.Equal(t, FlagActive, v.Flag(adopted.Add(11*time.Minute), th))
	assert.Equal(t, FlagIdle, v.Flag(last.Add(th.IdleAfter), th))
	require.NoError(t, r.SetState("bee", core.Stopped))
	require.NoError(t, r.SetState("bee", core.Running))
	assert.Equal(t, FlagUnused, r.All()[0].Flag(adopted.Add(time.Hour), th))
}
