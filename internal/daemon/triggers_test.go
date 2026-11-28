package daemon

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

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
	assert.Equal(t, "operator", set.Trigger.Owner)
	assert.Equal(t, trigger.Active, set.Trigger.State)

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

func signal(t *testing.T, n *node, name, auth, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, n.url+"/v1/signal/"+name, strings.NewReader(body))
	require.NoError(t, err)
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestACallTriggerIsFiredByItsKeyAloneNeverTheOperatorsToken(t *testing.T) {
	n := startNode(t, map[string]string{"a": ""})
	ctx := context.Background()
	call := manualTrigger("alert", "team")
	call.Signal = trigger.Signal{Kind: trigger.SignalCall}
	set, err := n.client.SetTrigger(ctx, call)
	require.NoError(t, err)
	key := set.Key
	require.NotEmpty(t, key)
	assert.Empty(t, set.Trigger.KeyHash, "the hash is pao's alone")
	listed, err := n.client.Triggers(ctx)
	require.NoError(t, err)
	assert.Empty(t, listed[0].KeyHash)

	for _, c := range []struct{ name, auth string }{
		{"alert", ""}, {"alert", "pt_wrong"}, {"alert", n.token}, {"nope", key},
	} {
		code, body := signal(t, n, c.name, c.auth, "x")
		assert.Equal(t, http.StatusUnauthorized, code, "%s with %q", c.name, c.auth)
		assert.Contains(t, body, "unauthorized")
	}
	tasks, err := n.client.Tasks(ctx)
	require.NoError(t, err)
	assert.Empty(t, tasks, "nothing fired")

	code, _ := signal(t, n, "alert", key, strings.Repeat("x", trigger.MaxPayload+1))
	assert.Equal(t, http.StatusRequestEntityTooLarge, code)

	code, body := signal(t, n, "alert", key, "disk full on db1")
	require.Equal(t, http.StatusAccepted, code, body)
	var called local.CalledJSON
	require.NoError(t, json.Unmarshal([]byte(body), &called))
	got, err := n.client.Task(ctx, called.Task)
	require.NoError(t, err)
	assert.Contains(t, got.Description, "disk full on db1")
	assert.Equal(t, "operator", got.Owner)

	code, _ = signal(t, n, "alert", key, "again")
	assert.Equal(t, http.StatusConflict, code, "its last task is not over")

	fresh, err := n.client.RotateTriggerKey(ctx, "alert")
	require.NoError(t, err)
	_, err = n.client.CancelTask(ctx, called.Task, "")
	require.NoError(t, err)
	code, _ = signal(t, n, "alert", key, "old key")
	assert.Equal(t, http.StatusUnauthorized, code)
	code, _ = signal(t, n, "alert", fresh, "new key")
	assert.Equal(t, http.StatusAccepted, code)
}

func TestAReminderReachesTheOperatorAndMakesNoTask(t *testing.T) {
	n := startNode(t, map[string]string{"a": ""})
	ctx := context.Background()
	_, err := n.client.SetTrigger(ctx, trigger.Trigger{Name: "stretch", Signal: trigger.Signal{Kind: trigger.SignalManual}, Notify: "stand up and stretch"})
	require.NoError(t, err)
	made, err := n.client.FireTrigger(ctx, "stretch", "")
	require.NoError(t, err)
	assert.Empty(t, made.ID)
	got := n.next(t)
	assert.Equal(t, "pao", got.Sender)
	assert.Equal(t, "[automated-notification] Reminder (stretch): stand up and stretch", got.Text, "a reminder carries the notice label (ADR-0061 point 3)")
	tasks, err := n.client.Tasks(ctx)
	require.NoError(t, err)
	assert.Empty(t, tasks)
}

func TestAPausedTaskTellsItsOperatorOwnerOnceLabelled(t *testing.T) {
	n := startNodeWith(t, map[string]string{"a": ""}, nil, func(o *Options) { o.DispatchEvery = 50 * time.Millisecond })
	ctx := context.Background()
	created, err := n.client.CreateTask(ctx, local.NewTaskJSON{Title: "x", Description: "y", Done: "z", Tags: []string{"temp"}})
	require.NoError(t, err)
	_, err = n.client.RemoveGrant(ctx, local.GrantJSON{Subject: "operator", Kind: "agent", Tag: "temp"})
	require.NoError(t, err)
	got := n.next(t)
	assert.Equal(t, "pao", got.Sender)
	assert.True(t, strings.HasPrefix(got.Text, "[automated-notification] Task "+created.ID+" (x) is paused"), got.Text)
	quiet(t, n, 300*time.Millisecond, "the warning is the notice, not a second message")
}
