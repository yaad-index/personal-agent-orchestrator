package control

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

func (f *fakeTerm) gotPasted() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.pasted...)
}

func TestDeliveriesToAHeldAgentWaitAndKeepTheirOrder(t *testing.T) {
	term := &fakeTerm{panes: []string{"pane"}}
	p := New(term)
	ctx := context.Background()
	a, b := core.Profile{Name: "a"}, core.Profile{Name: "b"}

	release := p.Hold("a")
	require.NoError(t, p.Deliver(ctx, a, core.Message{Text: "one"}), "a held delivery is taken, not refused")
	require.NoError(t, p.Deliver(ctx, b, core.Message{Text: "to b"}))
	require.NoError(t, p.Type(ctx, "a", "/compact"))
	require.NoError(t, p.Deliver(ctx, a, core.Message{Text: "two"}))
	assert.Equal(t, []string{"b:to b", "a:/compact"}, term.gotPasted(), "only another agent's delivery, and pao's own command, reach a terminal")

	again := p.Hold("a")
	again()
	assert.Equal(t, []string{"b:to b", "a:/compact"}, term.gotPasted(), "a second hold on a held agent releases nothing")

	release()
	assert.Equal(t, []string{"b:to b", "a:/compact", "a:one", "a:two"}, term.gotPasted(), "on release, what was held, in order")
	release()
	require.NoError(t, p.Deliver(ctx, a, core.Message{Text: "three"}))
	assert.Equal(t, []string{"b:to b", "a:/compact", "a:one", "a:two", "a:three"}, term.gotPasted(), "after release, deliveries go straight through")

	pane, err := p.Pane(ctx, "a")
	require.NoError(t, err)
	assert.Equal(t, "pane", pane)
}
