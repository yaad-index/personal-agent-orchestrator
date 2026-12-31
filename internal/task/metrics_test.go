package task

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/metrics"
)

func TestTheStoreCountsEachStatusATaskEntersOnce(t *testing.T) {
	c := metrics.NewCounter("pao_test_transitions_total", "test", "status")
	st := &Store{Root: t.TempDir(), Transitions: c}
	id, err := NewID(at)
	require.NoError(t, err)
	tk := Task{ID: id, Title: "t", Description: "d", Done: "x", Tags: []string{"r"}, Owner: "operator", Status: Open, Created: at, Updated: at}

	require.NoError(t, st.Put(FolderOpen, tk))
	require.NoError(t, st.Put(FolderOpen, tk), "a write that keeps the status")
	tk.Status = Assigned
	require.NoError(t, st.Put(FolderOpen, tk))
	tk.Status = Done
	require.NoError(t, st.Put(FolderArchive, tk))
	require.NoError(t, st.Put("templates", tk), "a template is not work")

	assert.Equal(t, 1.0, c.Value("open"))
	assert.Equal(t, 1.0, c.Value("assigned"))
	assert.Equal(t, 1.0, c.Value("done"))

	// A new run of pao reads the status it finds before counting a change.
	again := &Store{Root: st.Root, Transitions: c}
	tk.Status = Open
	require.NoError(t, again.Put(FolderOpen, tk))
	require.NoError(t, again.Put(FolderOpen, tk))
	assert.Equal(t, 2.0, c.Value("open"))
	assert.Equal(t, 1.0, c.Value("done"), "the status found on disk is not counted again")
}

func TestAWaitIsRecordedWithItsKind(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "bee", Tags: []string{"r"}, Account: "sub"}}}
	h := headroomOf{"sub": false}
	d, s := dispatcher(t, opGrants("r"), fleet, h)
	before := metrics.DispatchWaits.Value(string(WaitBudget))
	tk := create(t, s, access.Operator, "r")
	for range 3 {
		d.Pass(context.Background())
	}
	got := get(t, s, tk.ID)
	kind, ok := got.WaitingKind()
	require.True(t, ok)
	assert.Equal(t, WaitBudget, kind)
	assert.GreaterOrEqual(t, metrics.DispatchWaits.Value(string(WaitBudget))-before, 1.0)

	h["sub"] = true
	assigned := metrics.DispatchOutcomes.Value(DispatchAssigned)
	d.Pass(context.Background())
	got = get(t, s, tk.ID)
	_, ok = got.WaitingKind()
	assert.False(t, ok, "an assigned task no longer waits")
	assert.GreaterOrEqual(t, metrics.DispatchOutcomes.Value(DispatchAssigned)-assigned, 1.0)
}

func TestAWaitKeptWithoutAKindIsOther(t *testing.T) {
	tk := Task{Status: Open, DispatchWait: &dispatchWait{Reason: "old", Since: time.Now()}}
	kind, ok := tk.WaitingKind()
	assert.True(t, ok)
	assert.Equal(t, WaitOther, kind)
}

func TestPickWaitKinds(t *testing.T) {
	assert.Equal(t, WaitAgentsBusy, pickWait(agentsBusy))
	assert.Equal(t, WaitBudget, pickWait("held: no agent that could run it has budget headroom"))
	assert.Equal(t, WaitBudget, pickWait("no agent; the selected profile has no budget headroom (account a)"))
	assert.Equal(t, WaitNoAgent, pickWait("no agent carries its tags"))
}

func TestDispatchAndWaitCountersStartWithEveryLabelValue(t *testing.T) {
	has := func(c *metrics.CounterVec, value string) bool {
		for _, s := range c.Family().Samples {
			if len(s.Labels) == 1 && s.Labels[0] == value {
				return true
			}
		}
		return false
	}
	for _, o := range []string{DispatchAssigned, DispatchOneOff, DispatchOneOffFailed} {
		assert.True(t, has(metrics.DispatchOutcomes, o), "outcome %s is a sample before it counts", o)
	}
	for _, k := range WaitKinds {
		assert.True(t, has(metrics.DispatchWaits, string(k)), "wait kind %s is a sample before it counts", k)
	}
	for _, s := range Statuses {
		assert.True(t, has(metrics.TaskTransitions, string(s)), "status %s is a sample before it counts", s)
	}
}
