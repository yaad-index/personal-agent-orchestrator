package main

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/trigger"
)

func TestTriggersSetSendsTheFilesTrigger(t *testing.T) {
	f := filepath.Join(t.TempDir(), "weekly.yaml")
	require.NoError(t, os.WriteFile(f, []byte("name: weekly\nsignal:\n  kind: time\n  daily: \"07:30\"\ntask:\n  title: Weekly report\n  description: Write it.\n  done: Posted.\n  tags: [reports]\n"), 0o600))
	s := newStubNode(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, map[string]any{"trigger": trigger.Trigger{Name: "weekly", State: trigger.Active}})
	})
	var out bytes.Buffer
	require.NoError(t, TriggersSetCmd{NodeFlags: s.flags(t), File: f}.run(&out))
	assert.Equal(t, "PUT /v1/triggers/weekly", s.path)
	assert.Contains(t, s.body, `"daily":"07:30"`)
	assert.Contains(t, s.body, `"tags":["reports"]`)
	assert.Equal(t, "weekly active\n", out.String())

	require.NoError(t, os.WriteFile(f, []byte("name: weekly\nsignal: {kind: manual}\nschedule: daily\n"), 0o600))
	err := TriggersSetCmd{NodeFlags: s.flags(t), File: f}.run(&out)
	assert.ErrorContains(t, err, "schedule", "an unknown field is an error, not ignored")
}

func TestTriggersFireAndList(t *testing.T) {
	s := newStubNode(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			writeJSON(w, 200, []trigger.Trigger{{Name: "weekly", State: trigger.Paused, Signal: trigger.Signal{Kind: trigger.SignalTime, Every: "24h"}, LastTask: "t-1"}})
			return
		}
		writeJSON(w, 200, task.Task{ID: "t-20300101-000000-000001"})
	})
	var out bytes.Buffer
	require.NoError(t, TriggersFireCmd{NodeFlags: s.flags(t), Name: "weekly", Payload: "disk full"}.run(&out))
	assert.Equal(t, "POST /v1/triggers/weekly/fire", s.path)
	assert.JSONEq(t, `{"payload":"disk full"}`, s.body)
	assert.Equal(t, "t-20300101-000000-000001\n", out.String())

	out.Reset()
	require.NoError(t, TriggersFireCmd{NodeFlags: s.flags(t), Name: "weekly", Title: "Report #41", Payload: "disk full"}.run(&out))
	assert.JSONEq(t, `{"title":"Report #41","payload":"disk full"}`, s.body)
	out.Reset()
	require.NoError(t, TriggersListCmd{NodeFlags: s.flags(t)}.run(&out))
	assert.Equal(t, "weekly\tpaused\tevery 24h\tt-1\n", out.String())
}

func TestANewCallTriggersKeyIsPrintedOnce(t *testing.T) {
	f := filepath.Join(t.TempDir(), "alert.yaml")
	require.NoError(t, os.WriteFile(f, []byte("name: alert\nsignal: {kind: call}\ntask:\n  title: Look\n  description: Look at it.\n  done: Looked.\n  tags: [ops]\n"), 0o600))
	s := newStubNode(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/triggers/alert/key" {
			writeJSON(w, 200, map[string]string{"key": "pt_rotated"})
			return
		}
		writeJSON(w, 200, map[string]any{"trigger": trigger.Trigger{Name: "alert", State: trigger.Active}, "key": "pt_new"})
	})
	var out bytes.Buffer
	require.NoError(t, TriggersSetCmd{NodeFlags: s.flags(t), File: f}.run(&out))
	assert.Contains(t, out.String(), "alert active\nkey: pt_new\n")
	assert.Contains(t, out.String(), "POST /v1/signal/alert")
	out.Reset()
	require.NoError(t, TriggersKeyCmd{NodeFlags: s.flags(t), Name: "alert"}.run(&out))
	assert.Contains(t, out.String(), "key: pt_rotated")
	assert.Equal(t, "POST /v1/triggers/alert/key", s.path)
}

func TestTriggersAcceptAndShowSayWhoMadeItAndWhetherItIsAccepted(t *testing.T) {
	s := newStubNode(t, func(w http.ResponseWriter, r *http.Request) {
		tr := trigger.Trigger{Name: "sweep", State: trigger.Active, Owner: "operator", Signal: trigger.Signal{Kind: trigger.SignalManual}, Maker: "agent:clerk"}
		if r.Method == http.MethodGet {
			tr.Unaccepted = true
		}
		writeJSON(w, 200, tr)
	})
	var out bytes.Buffer
	require.NoError(t, TriggersShowCmd{NodeFlags: s.flags(t), Name: "sweep"}.run(&out))
	assert.Contains(t, out.String(), "made by:   agent:clerk\n")
	assert.Contains(t, out.String(), "unaccepted: an agent set it without your answer")
	assert.Contains(t, out.String(), "pao triggers accept sweep")

	out.Reset()
	require.NoError(t, TriggersAcceptCmd{NodeFlags: s.flags(t), Name: "sweep"}.run(&out))
	assert.Equal(t, "POST /v1/triggers/sweep/accept", s.path)
	assert.Equal(t, "sweep accepted\n", out.String())
}

func TestTriggersSetExplainsMissingNameAndPreservesTagError(t *testing.T) {
	f := filepath.Join(t.TempDir(), "trigger.yaml")
	require.NoError(t, os.WriteFile(f, []byte("signal: {kind: manual}"), 0600))
	var out bytes.Buffer
	err := TriggersSetCmd{File: f}.run(&out)
	assert.ErrorContains(t, err, "set the trigger name")
	const msg = `undefined tag "missing" in node configuration. Choose a defined tag or correct its spelling`
	s := newStubNode(t, func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 400, map[string]string{"error": msg}) })
	require.NoError(t, os.WriteFile(f, []byte("name: report\nsignal: {kind: manual}\ntask: {tags: [missing]}"), 0600))
	err = TriggersSetCmd{NodeFlags: s.flags(t), File: f}.run(&out)
	assert.EqualError(t, err, "400: "+msg)
	assert.Empty(t, out.String())
}

func TestSignalTextShowsAScheduleBesideHowElseATemplateStarts(t *testing.T) {
	assert.Equal(t, "daily 07:30", signalText(trigger.Signal{Kind: trigger.SignalTime, Daily: "07:30"}))
	assert.Equal(t, "manual", signalText(trigger.Signal{Kind: trigger.SignalManual}))
	assert.Equal(t, "call", signalText(trigger.Signal{Kind: trigger.SignalCall}))
	assert.Equal(t, "call, every 1h", signalText(trigger.Signal{Kind: trigger.SignalCall, Every: "1h"}))
	assert.Equal(t, "manual, weekly Mon 09:00", signalText(trigger.Signal{Kind: trigger.SignalManual, Weekly: "Mon 09:00"}))
}
