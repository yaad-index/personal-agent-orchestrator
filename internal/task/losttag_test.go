package task

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
)

// TestAnOperatorLaunchedAgentsRunIsPausedTakenBackAndStoppedWhenItLosesATag pins
// ADR-0068 point 7: a run whose agent no longer carries a tag its task needs
// is paused, and the operator, the owner and the agent are told. An operator-launched
// agent's task is taken back from it, so the operator can resume it.
func TestAnOperatorLaunchedAgentsRunIsPausedTakenBackAndStoppedWhenItLosesATag(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "bee", Tags: []string{"r", "x"}, Account: "sub", Running: true}}}
	g := grants{"agent:boss": {tagGrant("agent:boss", "r"), tagGrant("agent:boss", "x")}, "operator": {tagGrant("operator", "r")}}
	d, s := dispatcher(t, g, fleet, headroomOf{"sub": true})
	s.Tell = fleet.Deliver
	n := &notices{}
	s.Notify = n.notify
	var warned []string
	d.Warn = func(text string) { warned = append(warned, text) }
	needsX := create(t, s, access.Agent("boss"), "r", "x")
	d.Pass(context.Background())
	require.Equal(t, "bee", get(t, s, needsX.ID).Assignee)

	d.PauseRunsOn(context.Background(), "bee", []string{"x", "y"})
	got := get(t, s, needsX.ID)
	assert.Equal(t, Paused, got.Status)
	assert.Empty(t, got.Assignee, "taken back from the operator-launched agent")
	assert.Equal(t, `paused: its agent bee no longer carries tag "x"`, got.Log[len(got.Log)-1].Text)
	require.Len(t, warned, 1)
	assert.Contains(t, warned[0], `Task `+needsX.ID+` (Weekly report) is paused: its agent bee no longer carries tag "x"`)
	notes := n.all()
	require.NotEmpty(t, notes)
	assert.Equal(t, "agent:boss: Task "+needsX.ID+` (Weekly report) is paused: the agent working it, bee, no longer carries tag "x", which the task needs. Only the operator can resume it.`, notes[len(notes)-1])
	sent := fleet.sent("bee")
	assert.Contains(t, sent[len(sent)-1], "Task "+needsX.ID+` (Weekly report) is paused: you no longer carry tag "x". Stop working on it.`)
	owners := fleet.ownersOf("bee")
	assert.Equal(t, "agent:boss", owners[len(owners)-1], "for the task's owner")

	resumed, err := s.Resume(context.Background(), access.Operator, needsX.ID)
	require.NoError(t, err, "not held up waiting for a one-off to be removed")
	assert.Equal(t, Open, resumed.Status)
}

func TestOnlyARunNeedingALostTagIsPaused(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{
		{Profile: "writer", Name: "bee", Tags: []string{"r"}, Account: "sub", Running: true},
		{Profile: "writer", Name: "wasp", Tags: []string{"x"}, Account: "sub", Running: true},
	}}
	d, s := dispatcher(t, opGrants("r", "x"), fleet, headroomOf{"sub": true})
	var warned []string
	d.Warn = func(text string) { warned = append(warned, text) }
	onBee := create(t, s, access.Operator, "r")
	onWasp := create(t, s, access.Operator, "x")
	d.Pass(context.Background())
	require.Equal(t, "bee", get(t, s, onBee.ID).Assignee)
	require.Equal(t, "wasp", get(t, s, onWasp.ID).Assignee)

	d.PauseRunsOn(context.Background(), "bee", []string{"x"})
	d.PauseRunsOn(context.Background(), "wasp", []string{"r"})
	assert.Equal(t, Assigned, get(t, s, onBee.ID).Status, "bee's task does not need x")
	assert.Equal(t, Assigned, get(t, s, onWasp.ID).Status, "nor wasp's r")
	assert.Empty(t, warned)
}

// TestAOneOffsRunKeepsItsAssigneeUntilItIsRemoved pins the one-off side of
// ADR-0068 point 7: its run is paused as a lost-tag run is (ADR-0062 point 4),
// and the dispatcher removes the one-off.
func TestAOneOffsRunKeepsItsAssigneeUntilItIsRemoved(t *testing.T) {
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r"), &fakeFleet{}, headroomOf{"sub": true}, o)
	tk := create(t, s, access.Operator, "r")
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })
	one := get(t, s, tk.ID).Assignee

	d.PauseRunsOn(context.Background(), one, []string{"r"})
	got := get(t, s, tk.ID)
	assert.Equal(t, Paused, got.Status)
	assert.Equal(t, one, got.Assignee, "kept until the one-off is removed")
	assert.Contains(t, got.Log[len(got.Log)-1].Text, "its one-off is stopped")
	passUntil(t, d, func() bool { _, killed := o.snapshot(); return len(killed) == 1 })
	// Kill returns before the dispatcher persists the removal.
	d.Wait()
	assert.True(t, get(t, s, tk.ID).Removed)
}
