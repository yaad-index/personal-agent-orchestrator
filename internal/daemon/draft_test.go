package daemon

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
)

// The operator records a draft with only a description, fills it in and
// promotes it on the local channel; a promotion that is not whole leaves the
// draft as it was (ADR-0115 points 2 and 3).
func TestTheOperatorDraftsAndPromotesATaskOnTheNode(t *testing.T) {
	n := startNode(t, map[string]string{"a": ""})
	ctx := context.Background()
	made, err := n.client.CreateTask(ctx, apitypes.NewTaskJSON{Profile: "writer", Description: "Look into the flaky backup.", Draft: true})
	require.NoError(t, err)
	assert.Equal(t, task.Draft, made.Status)
	assert.Equal(t, "Look into the flaky backup.", made.Title)

	_, err = n.client.PromoteTask(ctx, made.ID)
	assert.ErrorContains(t, err, "400")
	assert.ErrorContains(t, err, "stays a draft")
	got, err := n.client.Task(ctx, made.ID)
	require.NoError(t, err)
	assert.Equal(t, task.Draft, got.Status)

	done := "The cause is found."
	_, err = n.client.EditTask(ctx, made.ID, apitypes.EditTaskJSON{Done: &done, Tags: &[]string{"team"}})
	require.NoError(t, err)
	promoted, err := n.client.PromoteTask(ctx, made.ID)
	require.NoError(t, err)
	assert.NotEqual(t, task.Draft, promoted.Status)
	assert.Equal(t, task.FolderOpen, promoted.Folder)

	_, err = n.client.PromoteTask(ctx, made.ID)
	assert.ErrorContains(t, err, "not a draft")
}
