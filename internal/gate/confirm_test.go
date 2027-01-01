package gate

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

func confirmRequest() Request {
	return Request{Agent: "ana", Tool: "pao.cal__remove", Input: json.RawMessage(`{"q":"e1"}`),
		Note: `upstream "cal" asks the operator to confirm this call`, Attached: "Standup has 3 guests who will be told",
		Binaries: []string{"rm"}}
}

func TestAnUpstreamsFormIsAskedForThisOnceAlone(t *testing.T) {
	b := newBoard()
	g := &Gate{Asker: NewPending(b), AskTimeout: time.Second}
	got := make(chan Decision, 1)
	go func() { got <- g.Confirm(context.Background(), confirmRequest()) }()
	q := <-b.asked
	assert.Equal(t, []core.Action{
		{Label: "ALLOW ONCE", Command: "/pao allow q1"},
		{Label: "DENY", Command: "/pao deny q1"},
	}, q.Actions, "nothing to remember is offered")
	assert.NotContains(t, q.Text, "always")
	assert.Contains(t, q.Text, `agent "ana" has called pao.cal__remove: {"q":"e1"}`)
	assert.Contains(t, q.Text, "> Standup has 3 guests who will be told", "the server's message is quoted as data")
	assert.Empty(t, q.Binaries)

	// "always" typed anyway allows this once and remembers nothing
	require.NoError(t, g.Asker.(*Pending).Answer(access.Operator, "q1", Answer{Allow: true, Remember: true, Scope: ScopeAny}))
	d := <-got
	assert.True(t, d.Allow)
	assert.Equal(t, "approved by the operator for this once", d.Reason)
	o, _ := b.outcome("m1")
	assert.Equal(t, OutcomeAllowed, o)
}

func TestAnUpstreamsFormRefusedOrUnansweredRefusesTheCall(t *testing.T) {
	b := newBoard()
	g := &Gate{Asker: NewPending(b), AskTimeout: time.Second}
	got := make(chan Decision, 1)
	go func() { got <- g.Confirm(context.Background(), confirmRequest()) }()
	<-b.asked
	require.NoError(t, g.Asker.(*Pending).Answer(access.Operator, "q1", Answer{Reason: "not that one"}))
	assert.False(t, (<-got).Allow)

	g.AskTimeout = 30 * time.Millisecond
	go func() { got <- g.Confirm(context.Background(), confirmRequest()) }()
	<-b.asked
	d := <-got
	assert.False(t, d.Allow)
	assert.Equal(t, "no operator answer arrived in time", d.Reason)
}

func TestARedActionIsAskedForThisOnceAsOneAboutToRun(t *testing.T) {
	b := newBoard()
	g, _ := newGate(t, "", nil, NewPending(b))
	g.Groups = ShippedGroups()
	got := make(chan Decision, 1)
	go func() {
		got <- g.Decide(context.Background(), Request{Agent: "ana", Tool: "pao.kill", Input: json.RawMessage(`{"agent":"b"}`)})
	}()
	q := <-b.asked
	assert.Contains(t, q.Text, `agent "ana" wants to run pao.kill`, "not yet called: it runs on the answer")
	assert.Contains(t, q.Text, "pao.kill is in control-plane")
	assert.Equal(t, []core.Action{
		{Label: "ALLOW ONCE", Command: "/pao allow q1"},
		{Label: "DENY", Command: "/pao deny q1"},
	}, q.Actions)
	require.NoError(t, g.Asker.(*Pending).Answer(access.Operator, "q1", Answer{}))
	assert.False(t, (<-got).Allow)
}
