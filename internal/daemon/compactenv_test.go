package daemon

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/compact"
	"github.com/yaad-index/personal-agent-orchestrator/internal/control"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/prompt"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// paneTerm is a terminal that shows one pane, or fails to.
type paneTerm struct {
	pane string
	err  error
}

func (paneTerm) NewSession(context.Context, string, string, string, []string) error { return nil }
func (paneTerm) HasSession(context.Context, string) (bool, error)                   { return true, nil }
func (paneTerm) KillSession(context.Context, string) error                          { return nil }
func (t paneTerm) Capture(context.Context, string) (string, error)                  { return t.pane, t.err }
func (paneTerm) Paste(context.Context, string, string) error                        { return nil }
func (paneTerm) SendKeys(context.Context, string, ...string) error                  { return nil }

func compactTestEnv(t *testing.T, state core.State) (compactEnv, *registry.Registry) {
	t.Helper()
	reg := registry.New()
	require.NoError(t, reg.AddTemp(core.Profile{Name: "a", Blocking: `(?m)^\s*❯ `}, registry.TempInfo{}))
	require.NoError(t, reg.AddTemp(core.Profile{Name: "b"}, registry.TempInfo{}))
	require.NoError(t, reg.SetState("a", state))
	require.NoError(t, reg.SetState("b", state))
	quiet := gate.NotifyFunc(func(context.Context, string) error { return nil })
	return compactEnv{gauge: &compact.Gauge{}, reg: reg, gates: gate.NewPending(quiet), menus: prompt.NewPending(quiet),
		plane: control.New(paneTerm{pane: "working"}), label: func() string { return "[note]" }, quiet: time.Minute, now: time.Now}, reg
}

func TestAPendingQuestionAboutTheAgentAloneHoldsItsCompaction(t *testing.T) {
	e, _ := compactTestEnv(t, core.Running)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	assert.False(t, e.GateAsked("a"))
	assert.False(t, e.MenuAsked("a"))

	go func() { _, _ = e.gates.Ask(ctx, gate.Request{Agent: "b", Tool: "Bash"}, "ls") }()
	go func() { _ = e.menus.Ask(ctx, prompt.Question{Agent: "a", Excerpt: "pick"}) }()
	require.Eventually(t, func() bool { return e.GateAsked("b") && e.MenuAsked("a") }, 5*time.Second, time.Millisecond)
	assert.False(t, e.GateAsked("a"), "another agent's gate question is not this one's")
	assert.False(t, e.MenuAsked("b"), "another agent's menu question is not this one's")
}

func TestAPaneIsBlockedWhenItShowsAMenuOrCannotBeRead(t *testing.T) {
	ctx := context.Background()
	e, _ := compactTestEnv(t, core.Running)
	assert.False(t, e.Blocked(ctx, "a"))
	assert.False(t, e.Blocked(ctx, "b"), "a template with no blocking pattern shows no menu pao can see")

	e.plane = control.New(paneTerm{pane: "Allow?\n❯ yes\n  no"})
	assert.True(t, e.Blocked(ctx, "a"))
	e.plane = control.New(paneTerm{err: errors.New("no pane")})
	assert.True(t, e.Blocked(ctx, "a"), "a pane that cannot be read")
	assert.True(t, e.Blocked(ctx, "gone"), "an agent no longer here")

	starting, _ := compactTestEnv(t, core.Stopped)
	assert.True(t, starting.Blocked(ctx, "b"), "an agent not yet running, as one still starting")
}

func TestAnAgentIsQuietWhenItsTurnHasEndedAndNothingHasMoved(t *testing.T) {
	e, reg := compactTestEnv(t, core.Running)
	now := time.Now()
	e.now = func() time.Time { return now }
	reg.Touch("a", now.Add(-2*time.Minute), false)
	assert.False(t, e.Quiet("a"), "no reading yet: its turn is not known to have ended")

	e.gauge.Record("a", 100, core.ContextReading{Tokens: 60})
	assert.False(t, e.Quiet("a"), "stopped for a tool call")
	e.gauge.Record("a", 100, core.ContextReading{Tokens: 60, TurnEnded: true})
	assert.True(t, e.Quiet("a"))

	reg.Touch("a", now.Add(-30*time.Second), true)
	assert.False(t, e.Quiet("a"), "something reached it within the quiet interval")

	stopped, reg2 := compactTestEnv(t, core.Stopped)
	reg2.Touch("a", now.Add(-time.Hour), false)
	stopped.gauge.Record("a", 100, core.ContextReading{Tokens: 60, TurnEnded: true})
	assert.False(t, stopped.Quiet("a"), "an agent that is not running")
}

func TestAPrepPromptNeverStartsAnAgent(t *testing.T) {
	e, _ := compactTestEnv(t, core.Stopped)
	err := e.Notice(context.Background(), "a", "notes")
	assert.ErrorContains(t, err, "not running")
}
