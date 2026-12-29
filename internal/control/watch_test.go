package control

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/prompt"
)

// watching runs WatchMenus until the test ends, with stalled as given.
func watching(t *testing.T, p *Plane, stalled *atomic.Bool, stops *atomic.Int32) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.WatchMenus(ctx, menuProfile(time.Second), time.Millisecond, stalled.Load, func(context.Context) error {
			stops.Add(1)
			return nil
		})
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
}

func TestAQuietRunningAgentsMenuIsAskedOnceWhileShown(t *testing.T) {
	a := &asker{}
	p, lt := plane(t, a)
	a.answer = func(q prompt.Question) error {
		if a.count() == 1 {
			return q.Apply(context.Background(), prompt.Choice{Option: 2})
		}
		return q.Apply(context.Background(), prompt.Choice{Leave: true})
	}
	lt.set(colours)
	var stalled atomic.Bool
	var stops atomic.Int32
	stalled.Store(true)
	watching(t, p, &stalled, &stops)

	require.Eventually(t, func() bool { return a.count() == 1 }, 2*time.Second, time.Millisecond)
	time.Sleep(50 * time.Millisecond)
	assert.Equal(t, 1, a.count(), "asked once while it stays shown")
	lt.fakeTerm.mu.Lock()
	assert.Equal(t, []string{"a:Down,Down,Enter"}, lt.keys)
	lt.fakeTerm.mu.Unlock()

	lt.set("working…")
	time.Sleep(20 * time.Millisecond)
	lt.set(colours)
	require.Eventually(t, func() bool { return a.count() == 2 }, 2*time.Second, time.Millisecond, "gone and back: asked again")
}

func TestABusyAgentsScreenIsNotAskedAbout(t *testing.T) {
	a := &asker{}
	p, lt := plane(t, a)
	lt.set(colours)
	var stalled atomic.Bool
	var stops atomic.Int32
	watching(t, p, &stalled, &stops)
	time.Sleep(50 * time.Millisecond)
	assert.Zero(t, a.count(), "not quiet long enough")

	stalled.Store(true)
	require.Eventually(t, func() bool { return a.count() == 1 }, 2*time.Second, time.Millisecond)
}

func TestARunningAgentsScreenWithNoMenuReadIsNotAskedAbout(t *testing.T) {
	a := &asker{}
	p, lt := plane(t, a)
	lt.set("────\n❯ \n────\n")
	var stalled atomic.Bool
	var stops atomic.Int32
	stalled.Store(true)
	watching(t, p, &stalled, &stops)
	time.Sleep(50 * time.Millisecond)
	assert.Zero(t, a.count(), "an input line, not a menu")
}

func TestAnAnsweredMenuStillOnScreenIsNotAskedAbout(t *testing.T) {
	a := &asker{}
	p, lt := plane(t, a)
	lt.set("Choose a colour\n\n❯ red\n  blue\npicked blue\nREADY>\n")
	var stalled atomic.Bool
	var stops atomic.Int32
	stalled.Store(true)
	watching(t, p, &stalled, &stops)
	time.Sleep(50 * time.Millisecond)
	assert.Zero(t, a.count(), "the agent is ready below the menu")
}

func TestAMenuBelowTheReadyPatternIsAskedAbout(t *testing.T) {
	a := &asker{}
	p, lt := plane(t, a)
	lt.set("READY>\nAllow this?\n\n❯ no\n  yes\n")
	var stalled atomic.Bool
	var stops atomic.Int32
	stalled.Store(true)
	watching(t, p, &stalled, &stops)
	require.Eventually(t, func() bool { return a.count() == 1 }, 2*time.Second, time.Millisecond)
}

func TestAMenuBelowTheReadyPatternIsAskedAboutPastAnOldCursorLine(t *testing.T) {
	a := &asker{}
	p, lt := plane(t, a)
	lt.set("❯ red\n\nREADY>\nAllow this?\n\n❯ no\n  yes\n")
	var stalled atomic.Bool
	var stops atomic.Int32
	stalled.Store(true)
	watching(t, p, &stalled, &stops)
	require.Eventually(t, func() bool { return a.count() == 1 }, 2*time.Second, time.Millisecond)
}

func TestWithoutAReadyPatternAMenuIsAskedAbout(t *testing.T) {
	a := &asker{}
	p, lt := plane(t, a)
	lt.set(colours)
	prof := menuProfile(time.Second)
	prof.Startup.ReadyPattern = ""
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.WatchMenus(ctx, prof, time.Millisecond, func() bool { return true }, nil)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	require.Eventually(t, func() bool { return a.count() == 1 }, 2*time.Second, time.Millisecond)
}

func TestClaudeCodesIdleInputLineDoesNotMatchItsBlockingPattern(t *testing.T) {
	// Claude Code 2.1.332 draws its idle input line as ❯ and a no-break space.
	idle := "──────\n❯ \n──────\n  ⏵⏵ bypass permissions on (shift+tab to cycle)\n"
	assert.False(t, mustRe(menuProfile(time.Second).Blocking).MatchString(idle))
	_, ok := prompt.Parse(idle)
	assert.False(t, ok)
}

func TestStoppingAtARunningAgentsMenuStopsIt(t *testing.T) {
	a := &asker{answer: func(q prompt.Question) error { return q.Apply(context.Background(), prompt.Choice{Stop: true}) }}
	p, lt := plane(t, a)
	lt.set(colours)
	var stalled atomic.Bool
	var stops atomic.Int32
	stalled.Store(true)
	watching(t, p, &stalled, &stops)
	require.Eventually(t, func() bool { return stops.Load() == 1 }, 2*time.Second, time.Millisecond)
	assert.Empty(t, lt.keys)
}

func TestARunningAgentsMenuThatChangedIsAskedAgain(t *testing.T) {
	a := &asker{}
	p, lt := plane(t, a)
	a.answer = func(q prompt.Question) error {
		if a.count() == 1 {
			lt.set("Choose a colour\n\n  red\n❯ blue\n  green\n")
			err := q.Apply(context.Background(), prompt.Choice{Option: 0})
			lt.set(colours)
			return err
		}
		return q.Apply(context.Background(), prompt.Choice{Leave: true})
	}
	lt.set(colours)
	var stalled atomic.Bool
	var stops atomic.Int32
	stalled.Store(true)
	watching(t, p, &stalled, &stops)
	require.Eventually(t, func() bool { return a.count() == 2 }, 2*time.Second, time.Millisecond)
	a.mu.Lock()
	defer a.mu.Unlock()
	assert.ErrorIs(t, a.errs[0], prompt.ErrChanged)
}

func TestWithoutBlockingNothingIsWatched(t *testing.T) {
	a := &asker{}
	p, lt := plane(t, a)
	lt.set(colours)
	prof := menuProfile(time.Second)
	prof.Blocking = ""
	done := make(chan struct{})
	go func() {
		p.WatchMenus(context.Background(), prof, time.Millisecond, func() bool { return true }, nil)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("it watches with nothing to watch for")
	}
	assert.Zero(t, a.count())
}

func TestLaunchIsReadyAtAnInputPromptWhateverTheBannerSaysAndHoweverStaleItsPattern(t *testing.T) {
	ft := &fakeTerm{panes: []string{"A banner no pattern knows\n──────\n❯\u00a0\n──────\n  some new footer wording\n"}}
	p := New(ft, WithPollInterval(time.Millisecond), WithInputGlyphs(func(core.Profile) []string { return []string{"❯"} }))
	prof := core.Profile{Name: "a", Startup: core.Startup{Command: "x", ReadyPattern: "for shortcuts", ReadyTimeout: 2 * time.Second}}
	require.NoError(t, p.Launch(context.Background(), prof))
	prof.Startup.ReadyPattern = ""
	require.NoError(t, p.Launch(context.Background(), prof))
}

func TestLaunchReadsTheInputPromptByTheGlyphsOfTheAgentsBackend(t *testing.T) {
	ft := &fakeTerm{panes: []string{"A banner\n──────\n❯\u00a0\n──────\n"}}
	p := New(ft, WithPollInterval(time.Millisecond), WithInputGlyphs(func(p core.Profile) []string {
		if p.Backend == "draws-it" {
			return []string{"❯"}
		}
		return []string{"›"}
	}))
	prof := core.Profile{Name: "a", Backend: "draws-it", Startup: core.Startup{Command: "x", ReadyTimeout: time.Second}}
	require.NoError(t, p.Launch(context.Background(), prof))
	prof.Backend = "draws-another"
	prof.Startup.ReadyTimeout = 50 * time.Millisecond
	var re *ReadinessError
	require.ErrorAs(t, p.Launch(context.Background(), prof), &re, "another backend's glyph is no input line")
}
