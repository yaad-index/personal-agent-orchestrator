package control

import (
	"context"
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/prompt"
)

// liveTerm is a fakeTerm whose pane the test sets as it goes.
type liveTerm struct {
	*fakeTerm
	mu   sync.Mutex
	pane string
}

func (l *liveTerm) set(p string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.pane = p
}

func (l *liveTerm) Capture(context.Context, string) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.pane, nil
}

const colours = "Choose a colour\n\n❯ red\n  blue\n  green\n"

func menuProfile(timeout time.Duration) core.Profile {
	p := profile(timeout)
	p.Blocking = `(?m)^\s*❯ `
	return p
}

// asker records the questions asked and answers each with answer.
type asker struct {
	mu     sync.Mutex
	asked  []prompt.Question
	errs   []error
	answer func(q prompt.Question) error
}

func (a *asker) ask(ctx context.Context, q prompt.Question) error {
	a.mu.Lock()
	a.asked = append(a.asked, q)
	a.mu.Unlock()
	if a.answer == nil {
		<-ctx.Done()
		return ctx.Err()
	}
	err := a.answer(q)
	a.mu.Lock()
	a.errs = append(a.errs, err)
	a.mu.Unlock()
	return err
}

func (a *asker) count() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.asked)
}

func plane(t *testing.T, a *asker) (*Plane, *liveTerm) {
	t.Helper()
	lt := &liveTerm{fakeTerm: &fakeTerm{}}
	return New(lt, WithPollInterval(time.Millisecond), WithSettle(5*time.Millisecond), WithAsk(a.ask)), lt
}

func TestAMenuNoPromptAnswersIsAskedAndTheChosenOptionsKeysSent(t *testing.T) {
	a := &asker{}
	p, lt := plane(t, a)
	a.answer = func(q prompt.Question) error {
		err := q.Apply(context.Background(), prompt.Choice{Option: 1})
		lt.set("READY>")
		return err
	}
	lt.set(colours)
	require.NoError(t, p.Launch(context.Background(), menuProfile(5*time.Second)))
	require.Equal(t, 1, a.count())
	q := a.asked[0]
	assert.Equal(t, "a", q.Agent)
	assert.True(t, q.Parsed)
	assert.Equal(t, []string{"red", "blue", "green"}, q.Menu.Options)
	assert.Contains(t, q.Excerpt, "Choose a colour")
	assert.Equal(t, []string{"a:Down,Enter"}, lt.keys)
	assert.NoError(t, a.errs[0])
}

func TestAnAnswerToAMenuThatChangedSendsNothingAndTheNewMenuIsAsked(t *testing.T) {
	a := &asker{}
	p, lt := plane(t, a)
	a.answer = func(q prompt.Question) error {
		if len(a.asked) == 1 {
			lt.set("Choose a size\n\n❯ small\n  large\n")
			return q.Apply(context.Background(), prompt.Choice{Option: 1})
		}
		err := q.Apply(context.Background(), prompt.Choice{Option: 0})
		lt.set("READY>")
		return err
	}
	lt.set(colours)
	require.NoError(t, p.Launch(context.Background(), menuProfile(5*time.Second)))
	require.Equal(t, 2, a.count())
	assert.ErrorIs(t, a.errs[0], prompt.ErrChanged)
	assert.Equal(t, []string{"small", "large"}, a.asked[1].Menu.Options)
	assert.Equal(t, []string{"a:Enter"}, lt.keys, "only the answer to the menu still shown was sent")
}

func TestAMenuWhoseCursorMovedIsNotAnswered(t *testing.T) {
	a := &asker{}
	p, lt := plane(t, a)
	a.answer = func(q prompt.Question) error {
		if a.count() > 1 {
			return q.Apply(context.Background(), prompt.Choice{Leave: true})
		}
		lt.set("Choose a colour\n\n  red\n❯ blue\n  green\n")
		return q.Apply(context.Background(), prompt.Choice{Option: 2})
	}
	lt.set(colours)
	err := p.Launch(context.Background(), menuProfile(200*time.Millisecond))
	var re *ReadinessError
	require.ErrorAs(t, err, &re)
	assert.ErrorIs(t, a.errs[0], prompt.ErrChanged)
	assert.Empty(t, lt.keys)
}

func TestAMenuIsAskedAgainWhenAnAnswerFoundItGoneAndItCameBack(t *testing.T) {
	a := &asker{}
	p, lt := plane(t, a)
	a.answer = func(q prompt.Question) error {
		if a.count() == 1 {
			lt.set("redrawing")
			err := q.Apply(context.Background(), prompt.Choice{Option: 1})
			lt.set(colours)
			return err
		}
		err := q.Apply(context.Background(), prompt.Choice{Option: 1})
		lt.set("READY>")
		return err
	}
	lt.set(colours)
	require.NoError(t, p.Launch(context.Background(), menuProfile(5*time.Second)))
	require.Equal(t, 2, a.count(), "the same menu, asked again")
	assert.ErrorIs(t, a.errs[0], prompt.ErrChanged)
	assert.Equal(t, []string{"a:Down,Enter"}, lt.keys)
}

func TestAMenuShownLessThanTheSettleIsNotAsked(t *testing.T) {
	a := &asker{}
	lt := &liveTerm{fakeTerm: &fakeTerm{}}
	p := New(lt, WithPollInterval(time.Millisecond), WithSettle(time.Hour), WithAsk(a.ask))
	lt.set(colours)
	go func() {
		time.Sleep(50 * time.Millisecond)
		lt.set("READY>")
	}()
	require.NoError(t, p.Launch(context.Background(), menuProfile(5*time.Second)))
	assert.Zero(t, a.count(), "a menu still being drawn, or gone at once, is not asked")
}

func TestLeavingAMenuSendsNothingAndItIsNotAskedAgain(t *testing.T) {
	a := &asker{answer: func(q prompt.Question) error { return q.Apply(context.Background(), prompt.Choice{Leave: true}) }}
	p, lt := plane(t, a)
	lt.set(colours)
	err := p.Launch(context.Background(), menuProfile(200*time.Millisecond))
	var re *ReadinessError
	require.ErrorAs(t, err, &re, "left as it is: not ready")
	assert.Equal(t, 1, a.count())
	assert.Empty(t, lt.keys)
}

func TestStoppingAtAMenuEndsTheAgent(t *testing.T) {
	a := &asker{answer: func(q prompt.Question) error { return q.Apply(context.Background(), prompt.Choice{Stop: true}) }}
	p, lt := plane(t, a)
	lt.set(colours)
	err := p.Launch(context.Background(), menuProfile(5*time.Second))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "the operator stopped it")
	assert.Equal(t, []string{"a"}, lt.killed)
	assert.Empty(t, lt.keys)
}

func TestAMenuIsNotAskedWhenAPromptAnswersItOrNoBlockingIsSet(t *testing.T) {
	a := &asker{}
	p, lt := plane(t, a)
	lt.set(colours)
	known := []Prompt{{About: "colour", Pattern: mustRe(`Choose a colour`), Keys: []string{"Enter"}}}
	p.prompts = func(core.Profile) []Prompt { return known }
	err := p.Launch(context.Background(), menuProfile(100*time.Millisecond))
	require.Error(t, err)
	assert.Zero(t, a.count(), "a known prompt is answered, not asked")

	p.prompts = nil
	plain := menuProfile(100 * time.Millisecond)
	plain.Blocking = ""
	require.Error(t, p.Launch(context.Background(), plain))
	assert.Zero(t, a.count(), "without blocking, nothing is asked")
}

func TestAStableRuledMenuIsNotReadyWithoutAReadyPattern(t *testing.T) {
	a := &asker{}
	p, lt := plane(t, a)
	lt.set("Continue?\n──────\n❯ Yes\n  No\n")
	prof := menuProfile(100 * time.Millisecond)
	prof.Startup.ReadyPattern = ""
	require.Error(t, p.Launch(context.Background(), prof))
}

func TestAStableMarkedMenuIsNotReadyWithoutAReadyPattern(t *testing.T) {
	for name, pane := range map[string]string{
		"marked":   "Continue?\n──────\n❯ ● Yes\n  ○ No\n",
		"unmarked": "Continue?\n──────\n❯ ● Yes\n    No\n",
		"boxed":    "Continue?\n╭─────────╮\n│ > ● Yes │\n│   ○ No  │\n╰─────────╯\n",
	} {
		t.Run(name, func(t *testing.T) {
			a := &asker{}
			p, lt := plane(t, a)
			lt.set(pane)
			prof := menuProfile(100 * time.Millisecond)
			prof.Startup.ReadyPattern = ""
			require.Error(t, p.Launch(context.Background(), prof))
		})
	}
}

func TestABareCursorUnderAQuestionIsAskedWithNoOption(t *testing.T) {
	a := &asker{}
	p, lt := plane(t, a)
	lt.set("Continue?\n❯ \n")
	require.Error(t, p.Launch(context.Background(), menuProfile(100*time.Millisecond)))
	require.Equal(t, 1, a.count())
	assert.False(t, a.asked[0].Parsed)
}

func TestAMenuThatCannotBeReadIsAskedWithNoOption(t *testing.T) {
	a := &asker{}
	p, lt := plane(t, a)
	lt.set("Continue?\n❯ yes\n❯ no\n")
	require.Error(t, p.Launch(context.Background(), menuProfile(100*time.Millisecond)))
	require.Equal(t, 1, a.count())
	assert.False(t, a.asked[0].Parsed)
}

func TestAMenuQuestionExpiresWhenTheAgentBecomesReady(t *testing.T) {
	expired := make(chan struct{})
	a := &asker{}
	p, lt := plane(t, a)
	a.answer = nil
	p.ask = func(ctx context.Context, q prompt.Question) error {
		lt.set("READY>")
		<-ctx.Done()
		close(expired)
		return ctx.Err()
	}
	lt.set(colours)
	require.NoError(t, p.Launch(context.Background(), menuProfile(5*time.Second)))
	select {
	case <-expired:
	case <-time.After(2 * time.Second):
		t.Fatal("the question outlived the wait")
	}
}

func mustRe(s string) *regexp.Regexp { return regexp.MustCompile(s) }
