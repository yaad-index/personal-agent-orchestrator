package daemon

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/trigger"
)

func manualTrigger(name string, tags ...string) trigger.Trigger {
	return trigger.Trigger{Name: name, Signal: trigger.Signal{Kind: trigger.SignalManual},
		Task: trigger.Spec{Title: "Check the queue", Description: "Look at it.", Done: "Looked.", Tags: tags}}
}

func TestTheOperatorMakesAndFiresATriggerWhichMakesAnOrdinaryTask(t *testing.T) {
	n := startNode(t, map[string]string{"a": ""})
	ctx := context.Background()

	_, err := n.client.SetTrigger(ctx, manualTrigger("queue", "team", "admin"))
	assert.ErrorContains(t, err, "400")
	assert.ErrorContains(t, err, `does not hold tag "admin"`)

	set, err := n.client.SetTrigger(ctx, manualTrigger("queue", "team"))
	require.NoError(t, err)
	assert.Equal(t, "operator", set.Owner)
	assert.Equal(t, trigger.Active, set.State)

	made, err := n.client.FireTrigger(ctx, "queue", "queue depth 41")
	require.NoError(t, err)
	assert.Equal(t, "operator", made.Owner)
	assert.Equal(t, "queue", made.Trigger)
	got, err := n.client.Task(ctx, made.ID)
	require.NoError(t, err)
	assert.Contains(t, got.Description, "queue depth 41")

	_, err = n.client.FireTrigger(ctx, "queue", "")
	assert.ErrorContains(t, err, "409", "its last task is not over")
	_, err = n.client.CancelTask(ctx, made.ID, "")
	require.NoError(t, err)
	_, err = n.client.FireTrigger(ctx, "queue", "")
	require.NoError(t, err, "once it is over, it fires again")

	list, err := n.client.Triggers(ctx)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Len(t, list[0].Log, 4, "made, fired, skipped, fired")

	_, err = n.client.FireTrigger(ctx, "nope", "")
	assert.ErrorContains(t, err, "404")
	_, err = n.client.ResumeTrigger(ctx, "queue")
	assert.ErrorContains(t, err, "400")
	bad := manualTrigger("queue", "team")
	bad.Signal = trigger.Signal{Kind: trigger.SignalTime, Every: "10s"}
	_, err = n.client.SetTrigger(ctx, bad)
	assert.ErrorContains(t, err, "400")
	require.NoError(t, n.client.RemoveTrigger(ctx, "queue"))
	assert.ErrorContains(t, n.client.RemoveTrigger(ctx, "queue"), "404")
}

func TestAFiringWhoseOwnerLostTheTagPausesTheTriggerUntilResumed(t *testing.T) {
	n := startNode(t, map[string]string{"a": ""})
	ctx := context.Background()
	_, err := n.client.SetTrigger(ctx, manualTrigger("queue", "temp"))
	require.NoError(t, err)
	_, err = n.client.RemoveGrant(ctx, local.GrantJSON{Subject: "operator", Kind: "agent", Tag: "temp"})
	require.NoError(t, err)

	_, err = n.client.FireTrigger(ctx, "queue", "")
	assert.ErrorContains(t, err, "409")
	got, err := n.client.Trigger(ctx, "queue")
	require.NoError(t, err)
	assert.Equal(t, trigger.Paused, got.State)
	tasks, err := n.client.Tasks(ctx)
	require.NoError(t, err)
	assert.Empty(t, tasks, "no task was made")

	_, err = n.client.ResumeTrigger(ctx, "queue")
	assert.ErrorContains(t, err, `still does not hold tag "temp"`)
	_, err = n.client.AddGrant(ctx, local.GrantJSON{Subject: "operator", Kind: "agent", Tag: "temp"})
	require.NoError(t, err)
	resumed, err := n.client.ResumeTrigger(ctx, "queue")
	require.NoError(t, err)
	assert.Equal(t, trigger.Active, resumed.State)
	_, err = n.client.FireTrigger(ctx, "queue", "")
	require.NoError(t, err)
}
