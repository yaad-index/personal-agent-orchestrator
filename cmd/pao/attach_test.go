package main

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAttachAsksTheNodeWhereTheTerminalIsAndHandsOverToTmux(t *testing.T) {
	s := newStubNode(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"socket":"pao","session":"pao-bee"}`))
	})
	var got []string
	old := execTmux
	execTmux = func(argv []string) error { got = argv; return nil }
	t.Cleanup(func() { execTmux = old })

	require.NoError(t, AttachCmd{NodeFlags: s.flags(t), Agent: "bee"}.run(context.Background()))
	assert.Equal(t, "GET /v1/agents/bee/session", s.path)
	assert.Equal(t, "Bearer tok", s.auth)
	assert.Equal(t, []string{"tmux", "-L", "pao", "attach-session", "-t", "=pao-bee"}, got)

	require.NoError(t, AttachCmd{NodeFlags: s.flags(t), Agent: "bee", ReadOnly: true}.run(context.Background()))
	assert.Equal(t, []string{"tmux", "-L", "pao", "attach-session", "-t", "=pao-bee", "-r"}, got)
}

func TestAttachToAnAgentElsewhereSaysWhereAndRunsNoTmux(t *testing.T) {
	s := newStubNode(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"error":"agent \"bee\" runs on node \"n2\": attach to it on that node itself"}`))
	})
	ran := false
	old := execTmux
	execTmux = func([]string) error { ran = true; return nil }
	t.Cleanup(func() { execTmux = old })

	err := AttachCmd{NodeFlags: s.flags(t), Agent: "bee"}.run(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "on that node itself")
	assert.False(t, ran)
}

func TestAttachUsesOriginalWindowAndPane(t *testing.T) {
	pane := "@17.%23"
	s := newStubNode(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"socket":"pao","session":"pao-bee","pane":"` + pane + `"}`))
	})
	var got []string
	old := execTmux
	execTmux = func(argv []string) error { got = argv; return nil }
	t.Cleanup(func() { execTmux = old })
	cmd := AttachCmd{NodeFlags: s.flags(t), Agent: "bee", ReadOnly: true}
	require.NoError(t, cmd.run(t.Context()))
	require.Equal(t, []string{"tmux", "-L", "pao", "attach-session", "-t", "=pao-bee:@17.%23", "-r"}, got)
	got = nil
	pane = "other:0.0"
	require.Error(t, cmd.run(t.Context()))
	require.Nil(t, got)
}
