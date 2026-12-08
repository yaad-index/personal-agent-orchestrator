package prompt

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
)

type notes struct {
	mu      sync.Mutex
	asked   []gate.Question
	settled []string
}

func (n *notes) Announce(_ context.Context, q gate.Question) (string, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.asked = append(n.asked, q)
	return "h-" + q.ID, nil
}

func (n *notes) Settled(handle, outcome string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.settled = append(n.settled, handle+"="+outcome)
}

func (n *notes) last() gate.Question {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.asked[len(n.asked)-1]
}

func (n *notes) count() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.asked)
}

// waitAsked waits for the one question to be both waiting and announced: Ask
// lists it before it announces it, so a question can be listed that n has not
// been told of yet.
func waitAsked(t *testing.T, p *Pending, n *notes) Waiting {
	t.Helper()
	require.Eventually(t, func() bool { return len(p.List()) == 1 && n.count() == 1 }, 2*time.Second, time.Millisecond)
	return p.List()[0]
}

func TestAMenuQuestionShowsThePaneAndEachOptionsKeys(t *testing.T) {
	n := &notes{}
	p := NewPending(n)
	p.SetNode("n1")
	var applied []Choice
	q := Question{
		Agent: "bee", Excerpt: "Choose a colour\n\n❯ red\n  blue", Parsed: true,
		Menu:  Menu{Options: []string{"red", "blue"}, Cursor: 0},
		Apply: func(_ context.Context, c Choice) error { applied = append(applied, c); return nil },
	}
	done := make(chan error, 1)
	go func() { done <- p.Ask(context.Background(), q) }()
	w := waitAsked(t, p, n)
	assert.Equal(t, "n1.p1", w.ID)

	asked := n.last()
	assert.Contains(t, asked.Text, `agent "bee" is waiting on a menu`)
	assert.Contains(t, asked.Text, "> Choose a colour\n> \n> ❯ red\n>   blue\n", "the pane, quoted line by line")
	assert.Contains(t, asked.Text, "/pao choose n1.p1 1   red   (sends: Enter)")
	assert.Contains(t, asked.Text, "/pao choose n1.p1 2   blue   (sends: Down Enter)")
	var commands []string
	for _, a := range asked.Actions {
		commands = append(commands, a.Label+"|"+a.Command)
	}
	assert.Equal(t, []string{
		"1. red (Enter)|/pao choose n1.p1 1",
		"2. blue (Down Enter)|/pao choose n1.p1 2",
		"LEAVE IT|/pao choose n1.p1 leave",
		"STOP|/pao choose n1.p1 stop",
	}, commands)

	err := p.Answer(context.Background(), w.ID, Choice{Option: 3})
	require.ErrorIs(t, err, ErrNoOption)
	assert.Len(t, p.List(), 1, "a wrong option leaves the question waiting")

	require.NoError(t, p.Answer(context.Background(), w.ID, Choice{Option: 1}))
	require.NoError(t, <-done)
	assert.Equal(t, []Choice{{Option: 1}}, applied)
	assert.Empty(t, p.List())
	assert.ErrorIs(t, p.Answer(context.Background(), w.ID, Choice{Option: 0}), ErrNoSuchQuestion, "answered once")
	assert.Equal(t, []string{"h-n1.p1=answered"}, n.settled)
}

func TestAMenuThatCouldNotBeReadOffersOnlyLeaveAndStop(t *testing.T) {
	n := &notes{}
	p := NewPending(n)
	q := Question{Agent: "bee", Excerpt: "?", Apply: func(context.Context, Choice) error { return nil }}
	go func() { _ = p.Ask(context.Background(), q) }()
	w := waitAsked(t, p, n)
	assert.Len(t, n.last().Actions, 2)
	assert.Contains(t, n.last().Text, "no one menu could be read")
	require.ErrorIs(t, p.Answer(context.Background(), w.ID, Choice{Option: 0}), ErrNoOption)
	require.NoError(t, p.Answer(context.Background(), w.ID, Choice{Leave: true}))
}

func TestAnAnswerThatFoundTheMenuGoneIsToldAndSettledSo(t *testing.T) {
	n := &notes{}
	p := NewPending(n)
	q := Question{Agent: "bee", Parsed: true, Menu: Menu{Options: []string{"a", "b"}},
		Apply: func(context.Context, Choice) error { return ErrChanged }}
	done := make(chan error, 1)
	go func() { done <- p.Ask(context.Background(), q) }()
	w := waitAsked(t, p, n)
	assert.ErrorIs(t, p.Answer(context.Background(), w.ID, Choice{Option: 1}), ErrChanged, "the operator is told")
	assert.ErrorIs(t, <-done, ErrChanged, "and so is the wait, which asks again")
	assert.Contains(t, n.settled[0], "not sent: the prompt changed")
}

func TestAMenuQuestionExpiresWithItsWait(t *testing.T) {
	n := &notes{}
	p := NewPending(n)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- p.Ask(ctx, Question{Agent: "bee", Apply: func(context.Context, Choice) error { return nil }})
	}()
	w := waitAsked(t, p, n)
	cancel()
	require.ErrorIs(t, <-done, context.Canceled)
	assert.Empty(t, p.List())
	assert.ErrorIs(t, p.Answer(context.Background(), w.ID, Choice{Leave: true}), ErrNoSuchQuestion)
	assert.Equal(t, []string{"h-" + w.ID + "=" + gate.OutcomeExpired}, n.settled)
}

func TestTheOperatorsChoiceIsReadAsTyped(t *testing.T) {
	for in, want := range map[string]Choice{"1": {Option: 0}, "9": {Option: 8}, "leave": {Leave: true}, "stop": {Stop: true}} {
		c, ok := ParseChoice(in)
		require.True(t, ok, in)
		assert.Equal(t, want, c, in)
	}
	for _, in := range []string{"0", "10", "-1", "Enter", "", "LEAVE", "2 3"} {
		_, ok := ParseChoice(in)
		assert.False(t, ok, in)
	}
}
