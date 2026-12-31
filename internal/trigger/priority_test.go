package trigger

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
)

// A trigger gives each task it fires its priority; one exempt from the budget
// only the operator's trigger may give, checked when the trigger is set
// (ADR-0113 points 4 and 5).
func TestATriggerGivesItsTasksTheirPriority(t *testing.T) {
	e, ft, _, _ := engine(t)
	ft.held["agent:bee"] = []string{"reports"}
	high := report("nightly", Signal{Kind: SignalManual})
	high.Task.Priority = "high"
	_, _, err := e.Set(access.Operator, high)
	require.NoError(t, err)
	made, err := e.Fire(context.Background(), "nightly", FireInput{})
	require.NoError(t, err)
	assert.Equal(t, "high", made.Priority)

	agents := report("bees", Signal{Kind: SignalManual})
	agents.Task.Priority = "high"
	_, _, err = e.Set(access.Agent("bee"), agents)
	assert.ErrorIs(t, err, ErrForbidden, "an agent's trigger gives no exempt priority")
	agents.Task.Priority = "nope"
	_, _, err = e.Set(access.Agent("bee"), agents)
	assert.ErrorIs(t, err, ErrForbidden)
	agents.Task.Priority = "low"
	set, _, err := e.Set(access.Agent("bee"), agents)
	require.NoError(t, err)
	assert.Equal(t, "agent:bee", set.Maker)
	made, err = e.Fire(context.Background(), "bees", FireInput{})
	require.NoError(t, err)
	assert.Equal(t, set.Maker, made.Maker)
}
