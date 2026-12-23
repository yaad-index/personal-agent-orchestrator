package task

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
)

func withPriority(n New, p string) New { n.Priority = p; return n }

// A task carries one of the node's priorities, the default when its creator
// names none, and one exempt from the budget only the operator gives
// (ADR-0113 points 1, 4 and 5).
func TestATaskCarriesAPriorityAnExemptOneOnlyFromTheOperator(t *testing.T) {
	s, _ := adminService(t)
	ctx := context.Background()
	def, err := s.Create(ctx, access.Agent("bee"), newTask("r"))
	require.NoError(t, err)
	assert.Equal(t, "normal", def.Priority, "the default")
	low, err := s.Create(ctx, access.Agent("bee"), withPriority(newTask("r"), "low"))
	require.NoError(t, err)
	assert.Equal(t, "low", low.Priority)

	_, err = s.Create(ctx, access.Agent("bee"), withPriority(newTask("r"), "high"))
	assert.ErrorIs(t, err, ErrDenied, "an agent gives no priority exempt from the budget")
	assert.ErrorContains(t, err, `priority "high" is exempt from the budget, which only the operator gives a task`)
	_, err = s.Create(ctx, access.Agent("bee"), withPriority(newTask("r"), "urgent"))
	assert.ErrorIs(t, err, ErrBadRequest)
	assert.ErrorContains(t, err, `priority "urgent" is not one of [high normal low]`)

	high, err := s.Create(ctx, access.Operator, withPriority(newTask("r"), "high"))
	require.NoError(t, err)
	assert.Equal(t, "high", high.Priority)
	unaccepted := withPriority(newTask("r"), "high")
	unaccepted.Trigger, unaccepted.Unaccepted = "nightly", true
	_, err = s.Create(ctx, access.Operator, unaccepted)
	assert.ErrorIs(t, err, ErrDenied, "nor does a trigger the operator has not accepted")

	_, err = s.CreateForOperator(ctx, access.Agent("boss"), withPriority(newTask("r"), "high"))
	assert.ErrorIs(t, err, ErrDenied, "nor an agent making the operator's task")
}

// A node's own priorities replace the defaults: its labels, its order, its
// exempt ones and its default.
func TestANodesOwnPrioritiesAreUsed(t *testing.T) {
	s, _ := adminService(t)
	set := Priorities{Order: []string{"p0", "p1"}, Exempt: []string{"p0"}, Default: "p1"}
	s.Priorities = func() Priorities { return set }
	ctx := context.Background()
	got, err := s.Create(ctx, access.Agent("bee"), newTask("r"))
	require.NoError(t, err)
	assert.Equal(t, "p1", got.Priority)
	_, err = s.Create(ctx, access.Agent("bee"), withPriority(newTask("r"), "p0"))
	assert.ErrorIs(t, err, ErrDenied)
	_, err = s.Create(ctx, access.Agent("bee"), withPriority(newTask("r"), "high"))
	assert.ErrorIs(t, err, ErrBadRequest, "the default set's labels are not this node's")

	// A default the operator made exempt is taken by a task that names none,
	// an agent's too: the operator's choice, which config check notes; naming
	// it is still the operator's alone. The set is read at each use, so the
	// change is seen without a new service.
	set.Default = "p0"
	got, err = s.Create(ctx, access.Agent("bee"), newTask("r"))
	require.NoError(t, err)
	assert.Equal(t, "p0", got.Priority)
	got, err = s.CreateForOperator(ctx, access.Agent("boss"), newTask("r"))
	require.NoError(t, err)
	assert.Equal(t, "p0", got.Priority)
	_, err = s.Create(ctx, access.Agent("bee"), withPriority(newTask("r"), "p0"))
	assert.ErrorIs(t, err, ErrDenied)
	set.Default = "p1"

	ps := s.priorities()
	assert.Equal(t, 0, ps.Rank("p0"))
	assert.Equal(t, 1, ps.Rank("gone"), "an unknown one ranks as the default")
	assert.Equal(t, "p1", ps.Of(Task{Priority: "gone"}))
	assert.Equal(t, "p1", ps.Of(Task{}), "a task from before priorities carries the default")
}

// A task's priority changes on the fly, waiting or worked, by whoever may
// edit it, an exempt one by the operator alone; the earlier one is kept in
// its log (ADR-0113 points 4 and 5).
func TestATasksPriorityChangesOnTheFly(t *testing.T) {
	s, fg := adminService(t)
	ctx := context.Background()
	bees, err := s.Create(ctx, access.Agent("bee"), newTask("r"))
	require.NoError(t, err)

	got, err := s.SetPriority(ctx, access.Agent("bee"), bees.ID, "low")
	require.NoError(t, err)
	assert.Equal(t, "low", got.Priority)
	e := got.Log[len(got.Log)-1]
	assert.Equal(t, LogEntry{At: e.At, By: "agent:bee", Kind: EntryEdit, Field: "priority", Text: "normal"}, e, "the earlier priority kept")
	require.NotEmpty(t, fg.asked)
	ask := fg.asked[len(fg.asked)-1]
	assert.Equal(t, ActionEdit, ask.Tool, "the gate is asked as for an edit")
	assert.Contains(t, string(ask.Input), `"changes":{"priority":"low"}`)

	_, err = s.SetPriority(ctx, access.Agent("bee"), bees.ID, "high")
	assert.ErrorIs(t, err, ErrDenied, "an agent raises no task to an exempt priority, its own included")
	_, err = s.SetPriority(ctx, access.Agent("wasp"), bees.ID, "normal")
	assert.ErrorIs(t, err, ErrNotFound, "one who cannot see it cannot change it")
	_, err = s.SetPriority(ctx, access.Agent("bee"), bees.ID, "nope")
	assert.ErrorIs(t, err, ErrBadRequest)

	got, err = s.SetPriority(ctx, access.Operator, bees.ID, "high")
	require.NoError(t, err)
	assert.Equal(t, "high", got.Priority)
	stored, err := s.Get(ctx, access.Operator, bees.ID)
	require.NoError(t, err)
	assert.Equal(t, "high", stored.Task.Priority)

	asked := len(fg.asked)
	_, err = s.SetPriority(ctx, access.Agent("bee"), bees.ID, "low")
	require.NoError(t, err)
	_, err = s.SetPriority(ctx, access.Operator, bees.ID, "high")
	require.NoError(t, err)
	same, err := s.SetPriority(ctx, access.Operator, bees.ID, "high")
	require.NoError(t, err)
	assert.Len(t, same.Log, len(got.Log)+2, "the same priority again logs nothing")
	assert.Len(t, fg.asked, asked+1, "and the gate was asked once, for the real change")

	_, err = s.Cancel(ctx, access.Operator, bees.ID, "")
	require.NoError(t, err)
	_, err = s.SetPriority(ctx, access.Operator, bees.ID, "low")
	assert.ErrorIs(t, err, ErrBadRequest, "a task that is over keeps its priority")
}
