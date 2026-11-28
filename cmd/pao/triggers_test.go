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
		writeJSON(w, 200, trigger.Trigger{Name: "weekly", State: trigger.Active})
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
	require.NoError(t, TriggersListCmd{NodeFlags: s.flags(t)}.run(&out))
	assert.Equal(t, "weekly\tpaused\tevery 24h\tt-1\n", out.String())
}
