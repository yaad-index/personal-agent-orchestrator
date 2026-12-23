package daemon

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/prompt"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

func TestAOneOffIsUnresponsiveOnlyWithNothingWaitingNothingRunningAndSilence(t *testing.T) {
	reg := registry.New()
	require.NoError(t, reg.AddTemp(core.Profile{Name: "a"}, registry.TempInfo{}))
	now := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	var asked []string
	r := taskResponsiveness{asking: func() []string { return asked }, reg: reg, after: 10 * time.Minute, now: func() time.Time { return now }}

	_, ok := r.Unresponsive("a")
	assert.False(t, ok, "no activity yet: not known to have stopped")
	_, ok = r.Unresponsive("gone")
	assert.False(t, ok)

	reg.Touch("a", now.Add(-10*time.Minute), true)
	silent, ok := r.Unresponsive("a")
	assert.True(t, ok)
	assert.Equal(t, 10*time.Minute, silent)

	reg.Touch("a", now.Add(-9*time.Minute), false)
	_, ok = r.Unresponsive("a")
	assert.False(t, ok, "it wrote within the window")

	now = now.Add(time.Hour)
	reg.CallStarted("a", "c1")
	_, ok = r.Unresponsive("a")
	assert.False(t, ok, "a call still running is not silence")
	reg.CallEnded("a", "c1")

	asked = []string{"b"}
	assert.False(t, r.Asking("a"), "another agent's question")
	_, ok = r.Unresponsive("a")
	assert.True(t, ok)

	asked = append(asked, "a")
	assert.True(t, r.Asking("a"))
	_, ok = r.Unresponsive("a")
	assert.False(t, ok, "a question waiting on the operator is not unresponsiveness")
}

func TestATranscriptsCallsAndResultsAreNoted(t *testing.T) {
	reg := registry.New()
	require.NoError(t, reg.AddTemp(core.Profile{Name: "a"}, registry.TempInfo{}))
	noteCall(reg, "a", core.Entry{Kind: core.KindToolCall, ToolID: "t1"})
	assert.True(t, reg.Calling("a"))
	noteCall(reg, "a", core.Entry{Kind: core.KindMessage, ToolID: "t1"})
	assert.True(t, reg.Calling("a"), "a message ends no call")
	noteCall(reg, "a", core.Entry{Kind: core.KindToolResult, ToolID: "t1"})
	assert.False(t, reg.Calling("a"))
}

func TestAGateQuestionAndAMenuQuestionBothWaitOnTheOperator(t *testing.T) {
	quiet := gate.NotifyFunc(func(context.Context, string) error { return nil })
	gates, menus := gate.NewPending(quiet), prompt.NewPending(quiet)
	asking := askingAgents(gates, menus)
	assert.Empty(t, asking())

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() { _, _ = gates.Ask(ctx, gate.Request{Agent: "a", Tool: "Bash"}, "{}") }()
	go func() { _ = menus.Ask(ctx, prompt.Question{Agent: "b"}) }()
	require.Eventually(t, func() bool { return len(asking()) == 2 }, 5*time.Second, 10*time.Millisecond)
	assert.ElementsMatch(t, []string{"a", "b"}, asking())
	cancel()
	require.Eventually(t, func() bool { return len(asking()) == 0 }, 5*time.Second, 10*time.Millisecond, "an ended question waits no more")
}
