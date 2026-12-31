package main

import (
	"bytes"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

func TestAgentCommandsPostTheirAction(t *testing.T) {
	s := newStubNode(t, noContent)
	f := s.flags(t)
	for action, run := range map[string]func(*bytes.Buffer) error{
		"start":   func(b *bytes.Buffer) error { return agentAction(f, b, "bee", "start") },
		"stop":    func(b *bytes.Buffer) error { return agentAction(f, b, "bee", "stop") },
		"restart": func(b *bytes.Buffer) error { return agentAction(f, b, "bee", "restart") },
	} {
		var out bytes.Buffer
		require.NoError(t, run(&out))
		assert.Equal(t, "POST /v1/agents/bee/"+action, s.path)
		assert.Equal(t, "Bearer tok", s.auth)
		assert.Contains(t, out.String(), "bee: "+action+" done")
	}
}

func TestAnAgentActionThatIsRefusedIsReportedWithItsStatus(t *testing.T) {
	s := newStubNode(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 409, map[string]string{"error": "temporary"})
	})
	err := agentAction(s.flags(t), &bytes.Buffer{}, "tmp", "stop")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "409")
}

func TestAgentTagsChangesAnAgentsTagsInOneCall(t *testing.T) {
	s := newStubNode(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, apitypes.TagsJSON{Tags: []string{"team", "night"}})
	})
	var out bytes.Buffer
	require.NoError(t, AgentTagsCmd{NodeFlags: s.flags(t), Name: "b", Add: []string{"night"}, Remove: []string{"old"}}.run(&out))
	assert.Equal(t, "agent b carries: team,night\n", out.String())
	assert.Equal(t, "PATCH /v1/agents/b/tags", s.path)
	assert.JSONEq(t, `{"add":["night"],"remove":["old"]}`, s.body)
	assert.ErrorContains(t, AgentTagsCmd{NodeFlags: s.flags(t), Name: "b"}.run(&out), "give --add or --remove")
}

func TestAgentModeShowsOrSetsAnAgentsMode(t *testing.T) {
	s := newStubNode(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, apitypes.AgentModeJSON{Set: "auto", Mode: "ask", From: []string{"careful"}})
	})
	var out bytes.Buffer
	require.NoError(t, AgentModeCmd{NodeFlags: s.flags(t), Name: "b", Mode: "auto"}.run(&out))
	assert.Equal(t, "b is set to auto mode, from its next action; in effect it is ask, from tag careful\n", out.String())
	assert.Equal(t, "PUT /v1/agents/b/mode", s.path)
	assert.JSONEq(t, `{"mode":"auto"}`, s.body)

	out.Reset()
	require.NoError(t, AgentModeCmd{NodeFlags: s.flags(t), Name: "b"}.run(&out))
	assert.Equal(t, "GET /v1/agents/b/mode", s.path)
	assert.Equal(t, "b is set to auto mode; in effect it is ask, from tag careful\n", out.String())
}

func TestAgentWorkdir(t *testing.T) {
	s := newStubNode(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, apitypes.NodeJSON{Agents: []apitypes.NodeAgentJSON{
			{Name: "other", Workdir: "/tmp/other"},
			{Name: "notes", Workdir: "/tmp/name with spaces"},
			{Name: "legacy"},
		}})
	})
	var out bytes.Buffer
	cmd := AgentWorkdirCmd{NodeFlags: s.flags(t), Name: "notes"}
	require.NoError(t, cmd.run(&out))
	assert.Equal(t, "GET /v1/node", s.path)
	assert.Equal(t, "Bearer tok", s.auth)
	assert.Equal(t, "/tmp/name with spaces\n", out.String())
	out.Reset()
	for _, cmd.Name = range []string{"legacy", "unknown"} {
		require.Error(t, cmd.run(&out))
		assert.Empty(t, out.String())
	}
}
