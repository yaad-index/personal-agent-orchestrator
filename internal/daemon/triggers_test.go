package daemon

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/adminapi"
	"github.com/yaad-index/personal-agent-orchestrator/internal/adminapi/client"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/nodeadmin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/trigger"
)

func manualTrigger(name string, tags ...string) trigger.Trigger {
	return trigger.Trigger{Name: name, Signal: trigger.Signal{Kind: trigger.SignalManual},
		Task: trigger.Spec{Profile: "writer", Title: "Check the queue", Description: "Look at it.", Done: "Looked.", Tags: tags}}
}

func TestTheOperatorMakesAndFiresATriggerWhichMakesAnOrdinaryTask(t *testing.T) {
	n := startNode(t, map[string]string{"a": ""})
	ctx := context.Background()

	set, err := n.client.SetTrigger(ctx, manualTrigger("queue", "team"))
	require.NoError(t, err)
	assert.Equal(t, "operator", set.Trigger.Owner)
	assert.Equal(t, trigger.Active, set.Trigger.State)

	made, err := n.client.FireTrigger(ctx, "queue", trigger.FireInput{Payload: "queue depth 41", Title: "Queue backlog"})
	require.NoError(t, err)
	assert.Equal(t, "operator", made.Owner)
	assert.Equal(t, "queue", made.Trigger)
	got, err := n.client.Task(ctx, made.ID)
	require.NoError(t, err)
	assert.Equal(t, "Queue backlog", got.Title)
	assert.Contains(t, got.Description, "queue depth 41")

	again, err := n.client.FireTrigger(ctx, "queue", trigger.FireInput{})
	require.NoError(t, err, "a firing while its last task is not over makes its task all the same")
	assert.NotEqual(t, made.ID, again.ID)
	assert.Equal(t, "queue", again.Trigger)
	assert.Equal(t, "Check the queue", again.Title)

	list, err := n.client.Triggers(ctx)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Len(t, list[0].Log, 3, "made, fired, fired: no firing is skipped")

	_, err = n.client.FireTrigger(ctx, "nope", trigger.FireInput{})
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

// TestTheOperatorsTriggerNeedsNoGrantOnItsTags pins ADR-0068 point 4: the
// operator holds every tag, so its trigger is made with any tag and is not
// paused at a firing when a grant on one is taken away.
func TestTheOperatorsTriggerNeedsNoGrantOnItsTags(t *testing.T) {
	n := startNode(t, map[string]string{"a": ""})
	ctx := context.Background()
	_, err := n.client.SetTrigger(ctx, manualTrigger("queue", "temp", "admin"))
	require.NoError(t, err, "admin is granted to no one")
	_, err = n.client.RemoveGrant(ctx, apitypes.GrantJSON{Subject: "operator", Kind: "agent", Tag: "temp"})
	require.NoError(t, err)

	made, err := n.client.FireTrigger(ctx, "queue", trigger.FireInput{})
	require.NoError(t, err)
	assert.Equal(t, "operator", made.Owner)
	got, err := n.client.Trigger(ctx, "queue")
	require.NoError(t, err)
	assert.Equal(t, trigger.Active, got.State)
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
	require.Empty(t, set.Key)
	key, err := n.client.RotateTriggerKey(ctx, "alert")
	require.NoError(t, err)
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

	code, body := signal(t, n, "alert?title=Check+disk+%2341", key, "disk full on db1")
	require.Equal(t, http.StatusAccepted, code, body)
	var called apitypes.CalledJSON
	require.NoError(t, json.Unmarshal([]byte(body), &called))
	got, err := n.client.Task(ctx, called.Task)
	require.NoError(t, err)
	assert.Equal(t, "Check disk #41", got.Title)
	assert.Contains(t, got.Description, "disk full on db1")
	assert.Equal(t, "operator", got.Owner)

	code, body = signal(t, n, "alert", key, "again")
	require.Equal(t, http.StatusAccepted, code, "a call while its last task is not over makes its task all the same")
	var again apitypes.CalledJSON
	require.NoError(t, json.Unmarshal([]byte(body), &again))
	second, err := n.client.Task(ctx, again.Task)
	require.NoError(t, err)
	assert.Equal(t, "Check the queue", second.Title)
	_, err = n.client.CancelTask(ctx, again.Task, "")
	require.NoError(t, err)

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
	made, err := n.client.FireTrigger(ctx, "stretch", trigger.FireInput{})
	require.NoError(t, err)
	assert.Empty(t, made.ID)
	got := n.next(t)
	assert.Equal(t, "pao", got.Sender)
	assert.Equal(t, "(automated-notification) Reminder (stretch): stand up and stretch", got.Text, "a reminder carries the notice label (ADR-0061 point 3)")
	tasks, err := n.client.Tasks(ctx)
	require.NoError(t, err)
	assert.Empty(t, tasks)
}

func TestCreationErrorsThroughLocalAPI(t *testing.T) {
	svc := &task.Service{Store: &task.Store{Root: t.TempDir()}, Undefined: func(tags []string) (string, bool) {
		for _, tag := range tags {
			if tag == "missing" {
				return tag, true
			}
		}
		return "", false
	}}
	engine := &trigger.Engine{Tasks: svc, Store: &trigger.Store{Dir: t.TempDir()}}
	srv, err := adminapi.New(nil, "token", adminapi.WithTasks(taskAPI{svc: svc}), adminapi.WithTriggers(triggersAPI{e: engine}))
	require.NoError(t, err)
	server := httptest.NewServer(srv.Handler())
	defer server.Close()
	client := &client.Client{URL: server.URL, Token: "token"}
	const parent = "t-20991231-000000-000000"
	_, err = client.CreateTask(context.Background(), apitypes.NewTaskJSON{Description: "draft", Draft: true, Parent: parent})
	assert.ErrorContains(t, err, "404: parent")
	assert.ErrorContains(t, err, parent)
	assert.ErrorContains(t, err, "omit parent")
	_, err = client.SetTrigger(context.Background(), manualTrigger("weekly", "missing"))
	assert.ErrorContains(t, err, "400:")
	assert.ErrorContains(t, err, `undefined tag "missing"`)
	assert.ErrorContains(t, err, "correct its spelling")
}

func TestRemovingAScheduleThroughTheLocalAPIKeepsItUnaccepted(t *testing.T) {
	svc := &task.Service{Store: &task.Store{Root: t.TempDir()}}
	engine := &trigger.Engine{Tasks: svc, Store: &trigger.Store{Dir: t.TempDir()}}
	tr := manualTrigger("sweep", "reports")
	tr.Signal.Every = "1h"
	tr.Owner, tr.State, tr.Created = "operator", trigger.Active, time.Now()
	tr.Maker, tr.Unaccepted = "agent:clerk", true
	require.NoError(t, engine.Store.Put(tr))
	srv, err := adminapi.New(nil, "token", adminapi.WithTriggers(triggersAPI{e: engine}))
	require.NoError(t, err)
	server := httptest.NewServer(srv.Handler())
	defer server.Close()
	client := &client.Client{URL: server.URL, Token: "token"}

	got, err := client.UnscheduleTrigger(context.Background(), "sweep")
	require.NoError(t, err)
	assert.Equal(t, trigger.Signal{Kind: trigger.SignalManual}, got.Signal)
	assert.True(t, got.Unaccepted, "removing a schedule accepts nothing")
	assert.Equal(t, "agent:clerk", got.Maker)

	_, err = client.UnscheduleTrigger(context.Background(), "sweep")
	assert.ErrorContains(t, err, "400:")
}

func TestRepeatedCallReturnsTheActiveTaskForItsTarget(t *testing.T) {
	store := &task.Store{Root: t.TempDir()}
	engine := &trigger.Engine{Tasks: &task.Service{Store: store}, Store: &trigger.Store{Dir: t.TempDir()}}
	srv, err := adminapi.New(nil, "token", adminapi.WithTriggers(triggersAPI{e: engine}))
	require.NoError(t, err)
	server := httptest.NewServer(srv.Handler())
	defer server.Close()
	client := &client.Client{URL: server.URL, Token: "token"}
	tr := manualTrigger("updates", "team")
	tr.Signal.Kind = trigger.SignalCall
	_, err = client.SetTrigger(t.Context(), tr)
	require.NoError(t, err)
	key, err := client.RotateTriggerKey(t.Context(), tr.Name)
	require.NoError(t, err)
	call := func(target, payload string) string {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL+"/v1/signal/updates?target="+target, strings.NewReader(payload))
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+key)
		res, err := server.Client().Do(req)
		require.NoError(t, err)
		defer func() { _ = res.Body.Close() }()
		require.Equal(t, http.StatusAccepted, res.StatusCode)
		var got apitypes.CalledJSON
		require.NoError(t, json.NewDecoder(res.Body).Decode(&got))
		require.NotEmpty(t, got.Task)
		return got.Task
	}
	first := call("item-1", "first")
	assert.Equal(t, first, call("item-1", "changed"))
	assert.NotEqual(t, first, call("item-2", "first"))
	entries, err := store.In(task.FolderOpen)
	require.NoError(t, err)
	assert.Len(t, entries, 2)
}

func TestTriggerConfigReloadAndRuntime(t *testing.T) {
	path, r := reloadNode(t, "")
	dir := filepath.Join(filepath.Dir(path), "triggers")
	require.NoError(t, os.Mkdir(dir, 0700))
	file := filepath.Join(dir, "alert.yaml")
	write := func(body string) { require.NoError(t, os.WriteFile(file, []byte(body), 0600)) }
	const body = "signal: {kind: call}\nnotify: hello\n"
	for _, extra := range []string{"key_hash: chosen", "name: other", "state: active", "---\nnotify: again"} {
		write(body + extra)
		_, _, err := CheckConfig(path)
		require.ErrorContains(t, err, "alert.yaml")
	}
	store := &trigger.Store{Dir: filepath.Join(filepath.Dir(path), "state", "triggers"), Live: r.Live}
	writer := config.NewStore(path, r.nb.Loader, r.Live)
	e := &trigger.Engine{Store: store, NodeAdmin: &nodeadmin.Service{Store: writer}, Tasks: &task.Service{}}
	r.Applied = func(*config.Config) { require.NoError(t, e.Reconcile()) }
	write(body)
	got, err := r.Reload()
	require.NoError(t, err)
	require.Contains(t, got.Applied, "triggers")
	tr, err := store.Get("alert")
	require.NoError(t, err)
	require.Empty(t, tr.KeyHash)
	key, err := e.RotateKey("alert")
	require.NoError(t, err)
	tr, err = store.Get("alert")
	require.NoError(t, err)
	tr.LastTask = "prior"
	require.NoError(t, store.Put(tr))
	runtime := filepath.Join(store.Dir, "alert.json")
	data, err := os.ReadFile(runtime)
	require.NoError(t, err)
	assert.NotContains(t, string(data), "hello")
	assert.NotContains(t, string(data), key)
	write("signal: {kind: wrong}\nnotify: bad")
	_, err = r.Reload()
	require.Error(t, err)
	for _, kind := range []string{"manual", "call"} {
		write("signal: {kind: " + kind + "}\nnotify: updated")
		_, err = r.Reload()
		require.NoError(t, err)
		next, err := store.Get("alert")
		require.NoError(t, err)
		assert.Equal(t, tr.KeyHash, next.KeyHash)
		assert.Equal(t, tr.Log, next.Log)
		assert.Equal(t, tr.LastTask, next.LastTask)
		assert.Equal(t, "updated", next.Notify)
	}
	tr.Notify = "edit"
	updated, issued, err := e.Set(access.Operator, tr)
	require.NoError(t, err)
	assert.Empty(t, issued)
	assert.Equal(t, tr.KeyHash, updated.KeyHash)
	data, err = os.ReadFile(file)
	require.NoError(t, err)
	assert.Contains(t, string(data), "edit")
	assert.NotContains(t, string(data), "key_hash")
	require.NoError(t, os.Remove(file))
	_, err = r.Reload()
	require.NoError(t, err)
	_, err = store.Get("alert")
	assert.ErrorIs(t, err, trigger.ErrNotFound)
	assert.NoFileExists(t, runtime)
}

type triggerAdminGate struct{ via string }

func (g triggerAdminGate) Decide(context.Context, gate.Request) gate.Decision {
	return gate.Decision{Allow: true, Via: g.via}
}

func TestManageConfiguredTrigger(t *testing.T) {
	path, r := reloadNode(t, "")
	store := &trigger.Store{Dir: filepath.Join(filepath.Dir(path), "state", "triggers"), Live: r.Live}
	e := &trigger.Engine{Store: store, NodeAdmin: &nodeadmin.Service{Store: config.NewStore(path, r.nb.Loader, r.Live), Gate: triggerAdminGate{}, Carries: func(string) []string { return []string{"ops"} }, TierOf: func([]string) config.NodeTier { return config.NodeAdmin }}, Tasks: &task.Service{}}
	ctx := context.Background()
	who := access.Agent("helper")
	tr, err := e.SetForOperator(ctx, who, trigger.Trigger{Name: "alert", Signal: trigger.Signal{Kind: trigger.SignalCall}, Notify: "hello", Level: "error"})
	require.NoError(t, err)
	tr.Unaccepted = true
	tr.KeyHash = "private"
	tr.State = trigger.Paused
	tr.LastTask = "prior"
	require.NoError(t, store.Put(tr))
	_, err = e.ManageTriggers(ctx, who, "accept", "alert", "")
	require.ErrorIs(t, err, trigger.ErrDenied)
	pending, err := store.Get("alert")
	require.NoError(t, err)
	require.True(t, pending.Unaccepted)
	e.NodeAdmin.Gate = triggerAdminGate{via: "operator"}
	for _, op := range []string{"list", "show", "accept", "resume", "rename", "remove"} {
		name, to := "alert", ""
		switch op {
		case "list":
			name = ""
		case "rename":
			to = "new"
		case "remove":
			name = "new"
		}
		ts, err := e.ManageTriggers(ctx, who, op, name, to)
		require.NoError(t, err, op)
		if op == "remove" {
			require.Empty(t, ts)
			continue
		}
		require.Len(t, ts, 1)
		if op == "accept" {
			require.False(t, ts[0].Unaccepted)
		}
		require.Empty(t, ts[0].KeyHash)
		if op == "rename" {
			require.Empty(t, ts[0].LastTask)
			require.Equal(t, "error", ts[0].Level)
		} else {
			require.Equal(t, "prior", ts[0].LastTask)
		}
		if op == "resume" {
			require.Equal(t, trigger.Active, ts[0].State)
		}
	}
	require.Empty(t, r.Live.Current().TriggerFiles)
}

func TestRootTriggerRenameAndPromotion(t *testing.T) {
	path, r := reloadNode(t, "")
	store := &trigger.Store{Dir: filepath.Join(filepath.Dir(path), "state", "triggers"), Live: r.Live}
	promoted := false
	svc := &nodeadmin.Service{Store: config.NewStore(path, r.nb.Loader, r.Live), Gate: triggerAdminGate{via: "operator"}, Carries: func(string) []string { return []string{"ops"} }, TierOf: func(tags []string) config.NodeTier {
		for _, tag := range tags {
			if tag == "ops" || promoted {
				return config.NodeRoot
			}
		}
		return config.NodeNone
	}}
	e := &trigger.Engine{Store: store, NodeAdmin: svc, Tasks: &task.Service{Store: &task.Store{Root: t.TempDir()}}}
	ctx, who := t.Context(), access.Agent("helper")
	tr, err := e.SetForOperator(ctx, who, manualTrigger("queue", "ops"))
	require.NoError(t, err)
	tr.State, tr.Unaccepted = trigger.Paused, true
	require.NoError(t, store.Put(tr))
	_, err = e.ManageTriggers(ctx, who, "rename", "queue", "next")
	require.NoError(t, err)
	got, err := store.Get("next")
	require.NoError(t, err)
	require.Equal(t, trigger.Paused, got.State)
	require.True(t, got.Unaccepted)
	require.Equal(t, who.String(), got.Maker)
	_, err = e.ManageTriggers(ctx, who, "resume", "next", "")
	require.NoError(t, err)
	made, err := e.Fire(ctx, "next", trigger.FireInput{})
	require.NoError(t, err)
	require.NotEmpty(t, made.ID)
	_, err = e.ManageTriggers(ctx, who, "remove", "next", "")
	require.NoError(t, err)
	_, err = e.SetForOperator(ctx, who, manualTrigger("ordinary", "team"))
	require.NoError(t, err)
	promoted = true
	_, err = e.Fire(ctx, "ordinary", trigger.FireInput{})
	require.ErrorIs(t, err, trigger.ErrForbidden)
}
