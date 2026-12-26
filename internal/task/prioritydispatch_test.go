package task

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
)

// A higher priority is assigned first, older first within one (ADR-0113
// point 6).
func TestAHigherPriorityIsAssignedFirst(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "bee", Tags: []string{"r"}, Account: "sub", Running: true}}}
	d, s := dispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true})
	ctx := context.Background()
	low, err := s.Create(ctx, access.Operator, withPriority(newTask("r"), "low"))
	require.NoError(t, err)
	normal, err := s.Create(ctx, access.Operator, newTask("r"))
	require.NoError(t, err)
	high, err := s.Create(ctx, access.Operator, withPriority(newTask("r"), "high"))
	require.NoError(t, err)

	d.Pass(ctx)
	assert.Equal(t, "bee", get(t, s, high.ID).Assignee, "the one agent goes to the highest, made last")
	assert.Empty(t, get(t, s, normal.ID).Assignee)
	assert.Empty(t, get(t, s, low.ID).Assignee)

	// Raised on the fly, low now goes before normal.
	_, err = s.SetPriority(ctx, access.Operator, low.ID, "high")
	require.NoError(t, err)
	_, err = s.Cancel(ctx, access.Operator, high.ID, "")
	require.NoError(t, err)
	d.Pass(ctx)
	assert.Equal(t, "bee", get(t, s, low.ID).Assignee)
	assert.Empty(t, get(t, s, normal.ID).Assignee)
}

// A task whose priority is exempt from the budget is dispatched to an account
// with no headroom, and its log says so; a gated one waits (ADR-0113 points 3
// and 8). With real headroom it says nothing.
func TestAnExemptPriorityIsDispatchedWithoutHeadroomAndSaysSo(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{
		{Profile: "writer", Name: "bee", Tags: []string{"r"}, Account: "spent", Running: true},
		{Profile: "writer", Name: "ant", Tags: []string{"r"}, Account: "spent", Running: true},
		{Profile: "writer", Name: "wasp", Tags: []string{"s"}, Account: "rich", Running: true},
	}}
	d, s := dispatcher(t, opGrants("r", "s"), fleet, headroomOf{"rich": true})
	ctx := context.Background()
	gated, err := s.Create(ctx, access.Operator, newTask("r"))
	require.NoError(t, err)
	exempt, err := s.Create(ctx, access.Operator, withPriority(newTask("r"), "high"))
	require.NoError(t, err)
	plain, err := s.Create(ctx, access.Operator, withPriority(newTask("s"), "high"))
	require.NoError(t, err)

	d.Pass(ctx)
	assert.Equal(t, "assigned to ant, under priority high, which the budget does not hold back: account spent has no budget headroom", last(get(t, s, exempt.ID)).Text)
	assert.Empty(t, get(t, s, gated.ID).Assignee, "a gated task waits, though bee is free")
	assert.Equal(t, "waiting: no agent that could run it has budget headroom", last(get(t, s, gated.ID)).Text)
	assert.Equal(t, "assigned to wasp", last(get(t, s, plain.ID)).Text, "with real headroom, nothing to say")

	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Tags: []string{"q", "temp"}, Account: "spent"}}}
	d, s = oneOffDispatcher(t, opGrants("q"), &fakeFleet{}, headroomOf{}, o)
	tk, err := s.Create(ctx, access.Operator, withPriority(newTask("q"), "high"))
	require.NoError(t, err)
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })
	assert.Equal(t, "assigned to writer-a, a one-off from profile writer, under priority high, which the budget does not hold back: account spent has no budget headroom", last(get(t, s, tk.ID)).Text)
	waits, err := s.Create(ctx, access.Operator, newTask("q"))
	require.NoError(t, err)
	d.Pass(ctx)
	assert.Empty(t, get(t, s, waits.ID).Assignee, "a gated task gets no one-off without headroom")
}
