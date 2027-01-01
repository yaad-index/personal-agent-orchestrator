package gate

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

type notes struct {
	mu   sync.Mutex
	got  []string
	err  error
	sent chan struct{}
}

func newNotes() *notes { return &notes{sent: make(chan struct{}, 8)} }

func (n *notes) notify(_ context.Context, text string) error {
	n.mu.Lock()
	n.got = append(n.got, text)
	err := n.err
	n.mu.Unlock()
	n.sent <- struct{}{}
	return err
}

func (n *notes) last() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.got[len(n.got)-1]
}

func ask(p *Pending, ctx context.Context, agent, tool, input string) <-chan Answer {
	out := make(chan Answer, 1)
	go func() {
		a, err := p.Ask(ctx, Request{Agent: agent, Tool: tool}, input)
		if err != nil {
			a = Answer{Reason: "ERR:" + err.Error()}
		}
		out <- a
	}()
	return out
}

func waitSent(t *testing.T, n *notes) {
	t.Helper()
	select {
	case <-n.sent:
	case <-time.After(2 * time.Second):
		t.Fatal("no notification")
	}
}

func idIn(t *testing.T, text string) string {
	t.Helper()
	i := strings.Index(text, "/pao allow ")
	require.GreaterOrEqual(t, i, 0, text)
	return strings.Fields(text[i+len("/pao allow "):])[0]
}

func TestAskAnnouncesAndWaitsForTheAnswer(t *testing.T) {
	n := newNotes()
	p := NewPending(NotifyFunc(n.notify))
	res := ask(p, context.Background(), "a", "Bash", `{"command":"ls"}`)
	waitSent(t, n)

	text := n.last()
	assert.Contains(t, text, `agent "a"`)
	assert.Contains(t, text, "Bash")
	assert.Contains(t, text, `{"command":"ls"}`)
	assert.Equal(t, 1, p.Waiting())

	require.NoError(t, p.Answer(access.Operator, idIn(t, text), Answer{Allow: true, Remember: true}))
	select {
	case a := <-res:
		assert.Equal(t, Answer{By: access.Operator, Allow: true, Remember: true}, a)
	case <-time.After(2 * time.Second):
		t.Fatal("Ask did not return")
	}
	assert.Zero(t, p.Waiting())
}

func TestEachQuestionHasItsOwnId(t *testing.T) {
	n := newNotes()
	p := NewPending(NotifyFunc(n.notify))
	r1 := ask(p, context.Background(), "a", "Bash", `{"c":1}`)
	waitSent(t, n)
	id1 := idIn(t, n.last())
	r2 := ask(p, context.Background(), "b", "Edit", `{"c":2}`)
	waitSent(t, n)
	id2 := idIn(t, n.last())
	require.NotEqual(t, id1, id2)

	require.NoError(t, p.Answer(access.Operator, id2, Answer{Allow: false, Reason: "no"}))
	assert.Equal(t, "no", (<-r2).Reason)
	select {
	case <-r1:
		t.Fatal("answering one question must not answer the other")
	case <-time.After(50 * time.Millisecond):
	}
	require.NoError(t, p.Answer(access.Operator, id1, Answer{Allow: true}))
	assert.True(t, (<-r1).Allow)
}

func TestAnAnswerIsTakenOnce(t *testing.T) {
	n := newNotes()
	p := NewPending(NotifyFunc(n.notify))
	res := ask(p, context.Background(), "a", "Bash", `{}`)
	waitSent(t, n)
	id := idIn(t, n.last())

	require.NoError(t, p.Answer(access.Operator, id, Answer{Allow: true}))
	<-res
	err := p.Answer(access.Operator, id, Answer{Allow: false})
	assert.ErrorIs(t, err, ErrNoSuchQuestion, "a second answer cannot flip a decision already made")
}

func TestUnknownQuestion(t *testing.T) {
	p := NewPending(NotifyFunc(newNotes().notify))
	assert.ErrorIs(t, p.Answer(access.Operator, "q404", Answer{Allow: true}), ErrNoSuchQuestion)
}

func TestACancelledQuestionStopsWaitingAndCannotBeAnswered(t *testing.T) {
	n := newNotes()
	p := NewPending(NotifyFunc(n.notify))
	ctx, cancel := context.WithCancel(context.Background())
	res := ask(p, ctx, "a", "Bash", `{}`)
	waitSent(t, n)
	id := idIn(t, n.last())

	cancel()
	select {
	case a := <-res:
		assert.Contains(t, a.Reason, "ERR:")
	case <-time.After(2 * time.Second):
		t.Fatal("Ask did not return after cancel")
	}
	assert.ErrorIs(t, p.Answer(access.Operator, id, Answer{Allow: true}), ErrNoSuchQuestion, "a late approval of a timed-out question is refused")
	assert.Zero(t, p.Waiting())
}

func TestANotificationFailureIsAnError(t *testing.T) {
	n := newNotes()
	n.err = errors.New("no channel")
	p := NewPending(NotifyFunc(n.notify))

	_, err := p.Ask(context.Background(), Request{Agent: "a", Tool: "Bash"}, `{}`)
	assert.ErrorContains(t, err, "no channel")
	assert.Zero(t, p.Waiting(), "nothing is left waiting for an operator who was never told")
}

func TestLongInputsAreClippedInTheQuestion(t *testing.T) {
	n := newNotes()
	p := NewPending(NotifyFunc(n.notify))
	ask(p, context.Background(), "a", "Bash", strings.Repeat("x", 5000))
	waitSent(t, n)
	assert.Less(t, len(n.last()), 1500)
	assert.Contains(t, n.last(), "…")
}

func TestTwoAnswersInARowTheSecondIsRefusedImmediately(t *testing.T) {
	n := newNotes()
	p := NewPending(NotifyFunc(n.notify))
	res := ask(p, context.Background(), "a", "Bash", `{}`)
	waitSent(t, n)
	id := idIn(t, n.last())

	// Both answers arrive before the waiter has woken: the first is taken, the
	// second must be refused rather than overwrite it or block.
	done := make(chan error, 1)
	go func() {
		if err := p.Answer(access.Operator, id, Answer{Allow: true}); err != nil {
			done <- err
			return
		}
		done <- p.Answer(access.Operator, id, Answer{Allow: false})
	}()
	select {
	case err := <-done:
		assert.ErrorIs(t, err, ErrNoSuchQuestion)
	case <-time.After(2 * time.Second):
		t.Fatal("the second answer blocked")
	}
	assert.True(t, (<-res).Allow, "the first answer stands")
}

// board is a Notifier that keeps what was announced and how each was settled.
type board struct {
	mu        sync.Mutex
	asked     chan Question
	settled   map[string]string
	handleErr error
	handle    string
}

func newBoard() *board {
	return &board{asked: make(chan Question, 4), settled: map[string]string{}, handle: "m1"}
}

func (b *board) Announce(_ context.Context, q Question) (string, error) {
	b.asked <- q
	return b.handle, b.handleErr
}

func (b *board) Settled(handle, outcome string) {
	b.mu.Lock()
	b.settled[handle] = outcome
	b.mu.Unlock()
}

func (b *board) outcome(handle string) (string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	o, ok := b.settled[handle]
	return o, ok
}

func TestAQuestionOffersItsAnswersAsActionsThatAreItsTypedCommands(t *testing.T) {
	b := newBoard()
	p := NewPending(b)
	res := ask(p, context.Background(), "a", "Bash", `{"command":"ls"}`)
	q := <-b.asked
	assert.Equal(t, "q1", q.ID)
	assert.Equal(t, "a", q.Agent, "the question names the agent whose call raised it")
	assert.Equal(t, []core.Action{
		{Label: "ALLOW", Command: "/pao allow q1"},
		{Label: "ALWAYS", Command: "/pao always q1"},
		{Label: "DENY", Command: "/pao deny q1"},
	}, q.Actions)
	for _, a := range q.Actions {
		assert.Contains(t, q.Text, a.Command+" ", "every action is a command the text names")
	}
	require.NoError(t, p.Answer(access.Operator, "q1", Answer{Allow: true}))
	<-res
}

// A question about commands an "always" may remember more widely offers that,
// naming the programs it would cover (ADR-0091).
func TestAQuestionAboutCommandsOffersAWiderAlways(t *testing.T) {
	b := newBoard()
	p := NewPending(b)
	go func() {
		_, _ = p.Ask(context.Background(), Request{Agent: "a", Tool: "Bash", Binaries: []string{"cd", "make"}}, `{"command":"cd x && make test"}`)
	}()
	q := <-b.asked
	assert.Equal(t, []core.Action{
		{Label: "ALLOW", Command: "/pao allow q1"},
		{Label: "ALWAYS", Command: "/pao always q1"},
		{Label: "ALWAYS: cd, make, ANY ARGS", Command: "/pao always q1 any"},
		{Label: "DENY", Command: "/pao deny q1"},
	}, q.Actions)
	for _, a := range q.Actions {
		assert.Contains(t, q.Text, a.Command+" ", "every action is a command the text names")
	}
	assert.Contains(t, q.Text, "/pao always q1  (allow and remember exactly this)")
	assert.NotContains(t, q.Text, "flags")
	assert.Contains(t, q.Text, "/pao always q1 any  (remember cd, make with any arguments)")
	assert.Equal(t, []string{"cd", "make"}, q.Binaries)
	assert.Equal(t, []string{"cd", "make"}, p.List()[0].Binaries, "listed with the question")
	require.NoError(t, p.Answer(access.Operator, "q1", Answer{Allow: true}))
}

func TestASettledQuestionIsClosedWithItsOutcome(t *testing.T) {
	for _, c := range []struct {
		ans  Answer
		want string
	}{
		{Answer{Allow: true}, OutcomeAllowed},
		{Answer{Allow: true, Remember: true}, OutcomeRemembered},
		{Answer{Reason: "no"}, OutcomeDenied},
		{Answer{}, OutcomeDenied},
		{Answer{Remember: true}, OutcomeDenied}, // the gate denies it, so it reads as denied
	} {
		b := newBoard()
		p := NewPending(b)
		res := ask(p, context.Background(), "a", "Bash", "ls")
		q := <-b.asked
		_, early := b.outcome("m1")
		assert.False(t, early, "not settled before it is answered")
		require.NoError(t, p.Answer(access.Operator, q.ID, c.ans))
		<-res
		got, ok := b.outcome("m1")
		assert.True(t, ok)
		assert.Equal(t, c.want, got, "%+v", c.ans)
	}
}

func TestAQuestionNoOneAnswersIsClosedAsExpired(t *testing.T) {
	b := newBoard()
	p := NewPending(b)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	res := ask(p, ctx, "a", "Bash", "ls")
	<-b.asked
	assert.Contains(t, (<-res).Reason, "ERR:")
	got, _ := b.outcome("m1")
	assert.Equal(t, OutcomeExpired, got)
}

func TestAQuestionPartlyAnnouncedIsClosedAndOneNotAnnouncedIsNot(t *testing.T) {
	b := newBoard()
	b.handleErr = errors.New("one channel failed")
	p := NewPending(b)
	assert.Contains(t, (<-ask(p, context.Background(), "a", "Bash", "ls")).Reason, "one channel failed")
	got, _ := b.outcome("m1")
	assert.Equal(t, OutcomeExpired, got, "what was shown is closed")
	assert.Zero(t, p.Waiting())

	b = newBoard()
	b.handle, b.handleErr = "", errors.New("nothing sent")
	p = NewPending(b)
	<-ask(p, context.Background(), "a", "Bash", "ls")
	b.mu.Lock()
	assert.Empty(t, b.settled, "nothing was shown, so nothing is closed")
	b.mu.Unlock()
}

func TestTheWaitingQuestionsAreListedUntilAnswered(t *testing.T) {
	p := NewPending(NotifyFunc(func(context.Context, string) error { return nil }))
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	p.now = func() time.Time { now = now.Add(time.Second); return now }
	assert.Empty(t, p.List())

	done := make(chan Answer, 2)
	for _, tool := range []string{"Bash", "Write"} {
		go func() {
			a, _ := p.Ask(context.Background(), Request{Agent: "a", Tool: tool}, `{"x":1}`)
			done <- a
		}()
		require.Eventually(t, func() bool { return len(p.List()) == map[string]int{"Bash": 1, "Write": 2}[tool] }, time.Second, time.Millisecond)
	}
	list := p.List()
	require.Len(t, list, 2)
	assert.Equal(t, "Bash", list[0].Tool, "oldest first")
	assert.Equal(t, "a", list[0].Agent)
	assert.Contains(t, list[0].Text, "wants to run Bash")
	assert.True(t, list[0].Asked.Before(list[1].Asked))

	require.NoError(t, p.Answer(access.Operator, list[0].ID, Answer{Allow: true}))
	assert.Len(t, p.List(), 1, "an answered question leaves the list at once")
	require.NoError(t, p.Answer(access.Operator, list[1].ID, Answer{}))
	<-done
	<-done
	assert.Empty(t, p.List())
}

func TestAQuestionThatTimesOutLeavesTheList(t *testing.T) {
	p := NewPending(NotifyFunc(func(context.Context, string) error { return nil }))
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _, _ = p.Ask(ctx, Request{Agent: "a", Tool: "Bash"}, `{}`) }()
	require.Eventually(t, func() bool { return len(p.List()) == 1 }, time.Second, time.Millisecond)
	cancel()
	require.Eventually(t, func() bool { return len(p.List()) == 0 }, time.Second, time.Millisecond)
}

func TestAQuestionStatesWhatAllowingItDoesAboveTheAction(t *testing.T) {
	b := newBoard()
	p := NewPending(b)
	go func() {
		_, _ = p.Ask(context.Background(), Request{Agent: "a", Tool: "Bash", Once: true, Note: "it runs reboot, in power",
			Described: []string{"Runs as root.", "Restarts the machine."}}, `{"command":"sudo reboot"}`)
	}()
	q := <-b.asked
	assert.True(t, strings.HasPrefix(q.Text, "Runs as root.\nRestarts the machine.\nagent \"a\" wants to run Bash: "), q.Text)
	assert.Contains(t, q.Text, "\nit runs reboot, in power\n", "pao's note stays below the action")
	require.NoError(t, p.Answer(access.Operator, "q1", Answer{Allow: true}))
}

func TestOnlyOwnerCanSettleAPersonalApproval(t *testing.T) {
	n := newNotes()
	p := NewPending(NotifyFunc(n.notify))
	p.Owner = func(string) string { return "owner" }
	out := ask(p, t.Context(), "bee", "pao.exec", "{}")
	waitSent(t, n)
	id := idIn(t, n.last())
	owner := access.Person("owner")
	require.Empty(t, p.ListFor(access.Operator))
	require.Empty(t, p.ListFor(access.Person("other")))
	require.Len(t, p.ListFor(owner), 1)
	p.MayAnswer = func(string, string) bool { return false }
	require.Empty(t, p.ListFor(owner))
	require.ErrorIs(t, p.Answer(owner, id, Answer{Allow: true}), ErrNoSuchQuestion)
	p.MayAnswer = nil
	require.ErrorIs(t, p.Answer(access.Person("other"), id, Answer{Allow: true}), ErrNoSuchQuestion)
	require.NoError(t, p.Answer(owner, id, Answer{Allow: true, Remember: true, By: access.Operator}))
	require.Equal(t, Answer{Allow: true, Remember: true, By: owner}, <-out)
}

func TestPersonCannotAnswerWithoutOwnerLookup(t *testing.T) {
	n := newNotes()
	p := NewPending(NotifyFunc(n.notify))
	out := ask(p, t.Context(), "bee", "tool", "{}")
	waitSent(t, n)
	id := idIn(t, n.last())
	require.ErrorIs(t, p.Answer(access.Person("owner"), id, Answer{Allow: true}), ErrNoSuchQuestion)
	require.NoError(t, p.Answer(access.Operator, id, Answer{}))
	require.False(t, (<-out).Allow)
}

func TestOwnerDecisionAttribution(t *testing.T) {
	a := &fakeAsker{ans: Answer{By: access.Person("owner"), Allow: true}}
	g := Gate{Asker: a}
	d := g.askRed(t.Context(), Request{}, "", "risk")
	require.Equal(t, "person:owner", d.Via)
	require.Equal(t, "approved by person:owner for this once", d.Reason)
	d = g.Confirm(t.Context(), Request{Tool: "tool", Input: []byte("{}")})
	require.Equal(t, "person:owner", d.Via)
	a.ans.Remember = true
	d = g.ask(t.Context(), Request{}, "", func(Scope, audience) error { return nil })
	require.Equal(t, "person:owner", d.Via)
	a.ans.Remember = false
	a.ans.Allow = false
	d = g.ask(t.Context(), Request{}, "", nil)
	require.Equal(t, "person:owner", d.Via)
	require.Equal(t, "denied by person:owner", d.Reason)
}

func TestOwnerCannotSettleControlPlaneApproval(t *testing.T) {
	for _, tool := range []string{"pao.node_admin.write", "pao.node_root.write", "pao.fire_trigger", "pao.set_operator_trigger", "pao.create_task"} {
		t.Run(tool, func(t *testing.T) {
			n := newNotes()
			p := NewPending(NotifyFunc(n.notify))
			p.Owner = func(string) string { return "owner" }
			out := ask(p, t.Context(), "bee", tool, "{}")
			waitSent(t, n)
			id := idIn(t, n.last())
			for _, allow := range []bool{true, false} {
				require.ErrorIs(t, p.Answer(access.Person("owner"), id, Answer{Allow: allow}), ErrNoSuchQuestion)
			}
			require.NoError(t, p.Answer(access.Operator, id, Answer{Allow: true}))
			require.Equal(t, Answer{Allow: true, By: access.Operator}, <-out)
		})
	}
}

func TestPersonalAlwaysStaysWithOwnerAndAgent(t *testing.T) {
	for _, tool := range []string{"Run", "Bash"} {
		t.Run(tool, func(t *testing.T) {
			asker := &fakeAsker{ans: Answer{Allow: true, Remember: true, By: access.Person("owner")}}
			g, path := newGate(t, "", nil, asker)
			owner := "owner"
			g.Owner = func(string) string { return owner }
			r := req(tool, `{"command":"make test"}`)
			require.True(t, g.Decide(t.Context(), r).Allow)
			var err error
			g.Policy, err = LoadPolicy(path)
			require.NoError(t, err)
			g.Asker = nil
			require.Equal(t, "rule", g.Decide(t.Context(), r).Via)
			r.Agent = "other"
			require.False(t, g.Decide(t.Context(), r).Allow)
			r.Agent = "a"
			owner = "other"
			require.False(t, g.Decide(t.Context(), r).Allow)
		})
	}
}

func TestNodeApprovalsExcludePersonalRules(t *testing.T) {
	g, _ := newGate(t, "", nil, nil)
	p := g.Policy
	owners := []audience{{Owner: "first", Agent: "a"}, {Owner: "second", Agent: "b"}}
	for _, a := range owners {
		require.NoError(t, p.remember("Run", "{}", a))
	}
	require.Empty(t, p.Remembered())
	require.NoError(t, p.Remember("Run", "{}"))
	rules := p.Remembered()
	require.Len(t, rules, 1)
	require.Nil(t, rules[0].Personal)
	changed, err := p.Forget("Run", rules[0].Match, nil, ScopeExact)
	require.NoError(t, err)
	require.True(t, changed)
	_, ok := p.Lookup("Run", "{}")
	require.False(t, ok)
	for _, a := range owners {
		_, ok := p.lookup("Run", "{}", a)
		require.True(t, ok)
	}
}
