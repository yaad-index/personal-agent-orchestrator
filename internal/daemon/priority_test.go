package daemon

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// The operator gives a task a priority, an exempt one included, and changes it
// on the local channel (ADR-0113 points 4 and 5).
func TestTheOperatorSetsATasksPriority(t *testing.T) {
	n := startNode(t, map[string]string{"a": ""})
	ctx := context.Background()
	made, err := n.client.CreateTask(ctx, apitypes.NewTaskJSON{Profile: "writer", Title: "Look", Description: "Look it up.", Done: "Looked.", Tags: []string{"team"}, Priority: "high"})
	require.NoError(t, err)
	assert.Equal(t, "high", made.Priority)
	plain, err := n.client.CreateTask(ctx, apitypes.NewTaskJSON{Profile: "writer", Title: "Look", Description: "Look it up.", Done: "Looked.", Tags: []string{"team"}})
	require.NoError(t, err)
	assert.Equal(t, "normal", plain.Priority, "the node's default")

	got, err := n.client.SetTaskPriority(ctx, plain.ID, "low")
	require.NoError(t, err)
	assert.Equal(t, "low", got.Priority)
	_, err = n.client.SetTaskPriority(ctx, plain.ID, "urgent")
	assert.ErrorContains(t, err, `priority "urgent" is not one of`)
	_, err = n.client.CreateTask(ctx, apitypes.NewTaskJSON{Profile: "writer", Title: "Look", Description: "Look it up.", Done: "Looked.", Tags: []string{"team"}, Priority: "urgent"})
	assert.ErrorContains(t, err, `priority "urgent" is not one of`)
}
