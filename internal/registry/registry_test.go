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
	add(t, r, core.Profile{Name: "a", Tags: []string{"x"}})

	p, st, ok := r.Lookup("a")
	require.True(t, ok)
	assert.Equal(t, "a", p.Name)
	assert.Equal(t, core.Stopped, st)

	_, _, ok = r.Lookup("missing")
	assert.False(t, ok)
}

func TestAddCopiesTags(t *testing.T) {
	r := New()
	tags := []string{"x"}
	add(t, r, core.Profile{Name: "a", Tags: tags})
	tags[0] = "mutated"

	p, _, _ := r.Lookup("a")
	assert.Equal(t, []string{"x"}, p.Tags)
}

func TestByTagOrderedByName(t *testing.T) {
	r := New()
	add(t, r, core.Profile{Name: "b", Tags: []string{"x"}})
	add(t, r, core.Profile{Name: "a", Tags: []string{"x", "y"}})
	add(t, r, core.Profile{Name: "c", Tags: []string{"y"}})

	var names []string
	for _, p := range r.ByTag("x") {
		names = append(names, p.Name)
	}
	assert.Equal(t, []string{"a", "b"}, names)
	assert.Empty(t, r.ByTag("none"))
}

func TestSetState(t *testing.T) {
	r := New()
	add(t, r, core.Profile{Name: "a"})
	require.NoError(t, r.SetState("a", core.Running))

	_, st, _ := r.Lookup("a")
	assert.Equal(t, core.Running, st)
	assert.Error(t, r.SetState("missing", core.Running))
}

func TestAStaleMarkHoldsUntilTheLinkIsNewOrTheStateChanges(t *testing.T) {
	r := New()
	add(t, r, core.Profile{Name: "a"})
	add(t, r, core.Profile{Name: "b"})
	assert.False(t, r.Stale("a"), "no agent starts stale")

	r.MarkStale("a")
	r.MarkStale("missing")
	assert.True(t, r.Stale("a"))
	assert.False(t, r.Stale("b"), "the mark is the agent's own")
	assert.False(t, r.Stale("missing"))
	all := r.All()
	assert.True(t, all[0].Stale, "a snapshot carries it")
	assert.False(t, all[1].Stale)
	temps := r.Temps()
	assert.True(t, temps[0].Stale, "a launch snapshot carries it")
	assert.False(t, temps[1].Stale)
	tv, ok := r.TempOf("a")
	require.True(t, ok)
	assert.True(t, tv.Stale, "so does one agent's launch snapshot")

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
	created := time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)
	require.NoError(t, r.AddTemp(core.Profile{Name: "tmp", Tags: []string{"x"}}, TempInfo{Created: created, Channel: "local", Profile: "r"}))

	_, _, ok := r.Lookup("tmp")
	require.True(t, ok, "an agent started from a profile is a first-class registered agent")
	assert.Len(t, r.ByTag("x"), 1, "and is addressable by tag")

	require.NoError(t, r.Remove("tmp"))
	_, _, ok = r.Lookup("tmp")
	assert.False(t, ok)
	assert.Empty(t, r.ByTag("x"))
	assert.Error(t, r.Remove("missing"))
}

func TestRemoveRemovesAnyAgentEvenARunningOne(t *testing.T) {
	r := New()
	add(t, r, core.Profile{Name: "a"})
	require.NoError(t, r.SetState("a", core.Running))
	require.NoError(t, r.Remove("a"))
	_, _, ok := r.Lookup("a")
	assert.False(t, ok)
}

func TestTempsListsEveryAgentByName(t *testing.T) {
	r := New()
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

func TestTempOfFindsEveryAgent(t *testing.T) {
	r := New()
	require.NoError(t, r.AddTemp(core.Profile{Name: "tmp", Tags: []string{"x"}}, TempInfo{Channel: "local", Profile: "r"}))

	v, ok := r.TempOf("tmp")
	require.True(t, ok)
	assert.Equal(t, "local", v.Info.Channel)
	v.Profile.Tags[0] = "mutated"
	again, _ := r.TempOf("tmp")
	assert.Equal(t, []string{"x"}, again.Profile.Tags, "a snapshot does not alias the registry")

	_, ok = r.TempOf("missing")
	assert.False(t, ok)
}

func TestAllListsEveryAgentByNameWithItsLaunchRecord(t *testing.T) {
	r := New()
	require.NoError(t, r.AddTemp(core.Profile{Name: "b", Tags: []string{"x"}}, TempInfo{Profile: "q"}))
	require.NoError(t, r.AddTemp(core.Profile{Name: "a"}, TempInfo{Channel: "local", Profile: "r"}))
	require.NoError(t, r.SetState("b", core.Running))

	got := r.All()
	require.Len(t, got, 2)
	assert.Equal(t, "a", got[0].Profile.Name)
	assert.Equal(t, "r", got[0].Info.Profile)
	assert.Equal(t, "b", got[1].Profile.Name)
	assert.Equal(t, "q", got[1].Info.Profile)
	assert.Equal(t, core.Running, got[1].State)

	got[1].Profile.Tags[0] = "mutated"
	assert.Equal(t, []string{"x"}, r.All()[1].Profile.Tags, "a snapshot does not alias the registry")
	assert.Empty(t, New().All())
}

func TestSetTagsChangesARunningOrStoppedAgentAtOnce(t *testing.T) {
	r := New()
	add(t, r, core.Profile{Name: "a", Tags: []string{"x", "y"}})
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

func TestActivityIsJudgedFromTheLaunchRecord(t *testing.T) {
	created := time.Date(2026, 12, 23, 8, 0, 0, 0, time.UTC)
	r := New()
	require.NoError(t, r.AddTemp(core.Profile{Name: "bee"}, TempInfo{Created: created}))
	view := func() AgentView { return r.All()[0] }
	th := DefaultThresholds
	assert.Equal(t, FlagStopped, view().Flag(created, th))
	require.NoError(t, r.SetState("bee", core.Running))
	assert.Equal(t, created, view().LastActivity, "launch is the baseline until the first event")
	r.Touch("bee", created.Add(9*time.Minute), false)
	assert.Equal(t, FlagActive, view().Flag(created.Add(10*time.Minute-time.Nanosecond), th))
	assert.Equal(t, FlagUnused, view().Flag(created.Add(10*time.Minute), th))
	r.Touch("bee", created.Add(11*time.Minute), true)
	assert.True(t, view().Received)
	last := created.Add(12 * time.Minute)
	r.Touch("bee", last, false)
	assert.Equal(t, last, view().LastActivity)
	assert.Equal(t, FlagActive, view().Flag(last.Add(30*time.Minute-time.Nanosecond), th))
	assert.Equal(t, FlagIdle, view().Flag(last.Add(30*time.Minute), th))
	require.NoError(t, r.SetState("bee", core.Stopped))
	assert.Equal(t, FlagStopped, view().Flag(last.Add(time.Hour), th))
}

func TestAnAdoptedAgentKeepsItsOwnActivityRecord(t *testing.T) {
	created := time.Date(2026, 12, 23, 8, 0, 0, 0, time.UTC)
	r := New()
	require.NoError(t, r.AddTemp(core.Profile{Name: "bee"}, TempInfo{Created: created}))
	require.NoError(t, r.Adopt("bee"))
	th := DefaultThresholds
	v := r.All()[0]
	assert.Equal(t, core.Running, v.State)
	assert.False(t, v.Received, "taking a session back delivers nothing")
	assert.Equal(t, FlagUnused, v.Flag(created.Add(th.UnusedAfter), th))

	last := created.Add(time.Hour)
	r.Touch("bee", created.Add(time.Minute), true)
	r.Recovered("bee", nil, last)
	v = r.All()[0]
	assert.Equal(t, last, v.LastActivity)
	assert.Equal(t, FlagActive, v.Flag(last.Add(th.IdleAfter-time.Nanosecond), th))
	assert.Equal(t, FlagIdle, v.Flag(last.Add(th.IdleAfter), th))
}

func TestAddTempRejectsAnyNameCollision(t *testing.T) {
	r := New()
	require.NoError(t, r.AddTemp(core.Profile{Name: "tmp"}, TempInfo{}))
	assert.ErrorIs(t, r.AddTemp(core.Profile{Name: "tmp"}, TempInfo{}), ErrDuplicate)
}

// add registers p with an empty launch record.
func add(t *testing.T, r *Registry, p core.Profile) {
	t.Helper()
	require.NoError(t, r.AddTemp(p, TempInfo{}))
}

func TestANameRegisteredAgainIsANewInstance(t *testing.T) {
	r := New()
	_, ok := r.Instance("a")
	assert.False(t, ok, "no agent, no instance")

	add(t, r, core.Profile{Name: "a", User: "alice"})
	first, ok := r.Instance("a")
	require.True(t, ok)
	assert.NotZero(t, first)
	require.NoError(t, r.SetState("a", core.Running))
	again, _ := r.Instance("a")
	assert.Equal(t, first, again, "a change of state is the same instance")

	require.NoError(t, r.Remove("a"))
	add(t, r, core.Profile{Name: "a", User: "bob"})
	second, ok := r.Instance("a")
	require.True(t, ok)
	assert.NotEqual(t, first, second, "the successor under the same name")
}
