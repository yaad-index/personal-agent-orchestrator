package control

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/tmux"
	"github.com/yaad-index/personal-agent-orchestrator/internal/tmux/tmuxtest"
)

// fakeTerm is a scripted Terminal for the logic that does not need a terminal.
type fakeTerm struct {
	mu       sync.Mutex
	sessions map[string]bool
	panes    []string // successive captures; the last one repeats
	captures int
	started  []string
	env      [][]string
	pasted   []string
	killed   []string
	keys     []string
}

func (f *fakeTerm) NewSession(_ context.Context, agent, _, command string, env []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sessions == nil {
		f.sessions = map[string]bool{}
	}
	f.sessions[agent] = true
	f.started = append(f.started, agent+":"+command)
	f.env = append(f.env, env)
	return nil
}

func (f *fakeTerm) HasSession(_ context.Context, agent string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sessions[agent], nil
}

func (f *fakeTerm) KillSession(_ context.Context, agent string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.sessions, agent)
	f.killed = append(f.killed, agent)
	return nil
}

func (f *fakeTerm) Capture(context.Context, string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	i := f.captures
	if i >= len(f.panes) {
		i = len(f.panes) - 1
	}
	f.captures++
	return f.panes[i], nil
}

func (f *fakeTerm) Paste(_ context.Context, agent, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pasted = append(f.pasted, agent+":"+text)
	return nil
}

func (f *fakeTerm) SendKeys(_ context.Context, agent string, keys ...string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.keys = append(f.keys, agent+":"+strings.Join(keys, ","))
	return nil
}

func profile(timeout time.Duration) core.Profile {
	return core.Profile{
		Name: "a",
		Startup: core.Startup{
			Command:      "run",
			ReadyPattern: `READY>`,
			ReadyTimeout: timeout,
		},
	}
}

func TestLaunchWaitsForReadyPattern(t *testing.T) {
	ft := &fakeTerm{panes: []string{"loading", "still loading", "welcome\nREADY>"}}
	p := New(ft, WithPollInterval(time.Millisecond))

	require.NoError(t, p.Launch(context.Background(), profile(time.Second)))
	assert.Equal(t, []string{"a:run"}, ft.started)
	assert.Equal(t, 3, ft.captures, "polls until the pane matches, then stops")
}

func TestLaunchTimeoutKeepsPaneOffTheErrorText(t *testing.T) {
	secret := "enter your token: hunter2"
	ft := &fakeTerm{panes: []string{secret}}
	p := New(ft, WithPollInterval(time.Millisecond))

	err := p.Launch(context.Background(), profile(20*time.Millisecond))
	require.Error(t, err)

	re, ok := AsReadinessError(err)
	require.True(t, ok)
	assert.Equal(t, secret, re.Pane(), "the operator can read the raw pane")
	assert.NotContains(t, err.Error(), "hunter2", "the pane must not leak through the error text")
	assert.Empty(t, ft.killed, "a stalled startup is flagged, not killed")
	assert.True(t, ft.sessions["a"], "the session stays up for the operator")
}

func TestLaunchGivesTheAgentItsEnvironment(t *testing.T) {
	ft := &fakeTerm{panes: []string{"READY>"}}
	p := New(ft, WithPollInterval(time.Millisecond), WithEnv(func(agent string) []string {
		return []string{"WHO=" + agent}
	}))

	require.NoError(t, p.Launch(context.Background(), profile(time.Second)))
	assert.Equal(t, [][]string{{"WHO=a"}}, ft.env)
}

func TestLaunchAddsTheEnvironmentTheCommandComesWith(t *testing.T) {
	ft := &fakeTerm{panes: []string{"READY>"}}
	p := New(ft, WithPollInterval(time.Millisecond),
		WithEnv(func(agent string) []string { return []string{"WHO=" + agent} }),
		WithCommand(func(core.Profile) (string, []string, error) { return "run", []string{"ADAPTER=1"}, nil }))

	require.NoError(t, p.Launch(context.Background(), profile(time.Second)))
	assert.Equal(t, [][]string{{"WHO=a", "ADAPTER=1"}}, ft.env)
}

func TestLaunchDoesNotRestartAnExistingSession(t *testing.T) {
	ft := &fakeTerm{sessions: map[string]bool{"a": true}, panes: []string{"READY>"}}
	p := New(ft, WithPollInterval(time.Millisecond))

	require.NoError(t, p.Launch(context.Background(), profile(time.Second)))
	assert.Empty(t, ft.started)
}

func TestLaunchHonoursContextCancel(t *testing.T) {
	ft := &fakeTerm{panes: []string{"never"}}
	p := New(ft, WithPollInterval(time.Hour))
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(20 * time.Millisecond); cancel() }()

	err := p.Launch(ctx, profile(time.Hour))
	assert.ErrorIs(t, err, context.Canceled)
}

func TestLaunchRejectsInvalidPattern(t *testing.T) {
	prof := profile(time.Second)
	prof.Startup.ReadyPattern = "("
	err := New(&fakeTerm{panes: []string{""}}).Launch(context.Background(), prof)
	assert.ErrorContains(t, err, "ready_pattern")
}

func TestDeliverPastesTheMessageWithTheSenderAsTheProfileOrTheNodeSays(t *testing.T) {
	m := core.Message{Sender: "h", Text: "hi", Channel: "chat"}
	for _, c := range []struct{ node, profile, want string }{
		{"", "", "a:hi"},
		{core.PrefixOff, "", "a:hi"},
		{core.PrefixName, "", "a:[h]: hi"},
		{core.PrefixChannel, "", "a:[h@chat]: hi"},
		{core.PrefixName, core.PrefixOff, "a:hi"},
		{core.PrefixOff, core.PrefixChannel, "a:[h@chat]: hi"},
	} {
		ft := &fakeTerm{}
		prof := profile(0)
		prof.MessagePrefix = c.profile
		require.NoError(t, New(ft, WithMessagePrefix(c.node)).Deliver(context.Background(), prof, m))
		assert.Equal(t, []string{c.want}, ft.pasted, "node %q, profile %q", c.node, c.profile)
	}
	ft := &fakeTerm{}
	require.NoError(t, New(ft, WithMessagePrefix(core.PrefixChannel)).Deliver(context.Background(), profile(0), core.Message{Sender: "h", Text: "hi"}))
	assert.Equal(t, []string{"a:[h]: hi"}, ft.pasted, "a message that came in on no channel shows its sender alone")
}

func TestKillIsIdempotent(t *testing.T) {
	ft := &fakeTerm{sessions: map[string]bool{"a": true}}
	p := New(ft)

	require.NoError(t, p.Kill(context.Background(), profile(0)))
	require.NoError(t, p.Kill(context.Background(), profile(0)))
	assert.Equal(t, []string{"a"}, ft.killed, "the second kill finds no session and does nothing")
}

func TestAsReadinessErrorIgnoresOtherErrors(t *testing.T) {
	_, ok := AsReadinessError(errors.New("other"))
	assert.False(t, ok)
	_, ok = AsReadinessError(fmt.Errorf("wrapped: %w", &ReadinessError{Agent: "a"}))
	assert.True(t, ok)
}

// The tests below run the control plane over real tmux.

func realPlane(t *testing.T) *Plane {
	t.Helper()
	tmuxtest.Need(t)
	sock := fmt.Sprintf("pao-ctl-test-%d", time.Now().UnixNano())
	d := tmux.New(tmux.WithSocket(sock), tmux.WithPasteSettle(50*time.Millisecond))
	t.Cleanup(func() {
		_ = exec.Command("tmux", "-L", sock, "kill-server").Run()
	})
	return New(d, WithPollInterval(25*time.Millisecond))
}

func realProfile(command string, timeout time.Duration) core.Profile {
	return core.Profile{
		Name: "a",
		Startup: core.Startup{
			Command:      command,
			ReadyPattern: `READY>`,
			ReadyTimeout: timeout,
		},
	}
}

func TestRealLaunchDeliverRestartKill(t *testing.T) {
	p := realPlane(t)
	ctx := context.Background()
	prof := realProfile(`sh -c "echo 'READY>'; exec cat"`, 5*time.Second)
	prof.MessagePrefix = core.PrefixName

	require.NoError(t, p.Launch(ctx, prof))
	require.NoError(t, p.Deliver(ctx, prof, core.Message{Sender: "h", Text: "ping"}))

	require.Eventually(t, func() bool {
		pane, err := p.term.Capture(ctx, "a")
		return err == nil && strings.Count(pane, "[h]: ping") == 2
	}, 5*time.Second, 50*time.Millisecond, "the line is typed once and echoed once")

	require.NoError(t, p.Restart(ctx, prof))
	pane, err := p.term.Capture(ctx, "a")
	require.NoError(t, err)
	assert.NotContains(t, pane, "ping", "a restart starts a fresh session")

	require.NoError(t, p.Kill(ctx, prof))
	exists, err := p.term.HasSession(ctx, "a")
	require.NoError(t, err)
	assert.False(t, exists)
}

func TestRealReadinessTimeoutShowsThePane(t *testing.T) {
	p := realPlane(t)
	ctx := context.Background()
	prof := realProfile(`sh -c 'echo please log in; exec cat'`, 500*time.Millisecond)

	err := p.Launch(ctx, prof)
	re, ok := AsReadinessError(err)
	require.True(t, ok, "got %v", err)
	assert.Contains(t, re.Pane(), "please log in")

	exists, herr := p.term.HasSession(ctx, "a")
	require.NoError(t, herr)
	assert.True(t, exists, "the stalled session is left for the operator")

	// A second Launch finds the session and checks it again rather than failing
	// on a duplicate.
	err = p.Launch(ctx, prof)
	_, ok = AsReadinessError(err)
	assert.True(t, ok, "got %v", err)
}

func TestKillTellsTheOwnerOfAnythingTiedToTheSessionThatItEnded(t *testing.T) {
	ft := &fakeTerm{sessions: map[string]bool{"a": true}}
	var stopped []string
	p := New(ft, WithOnStop(func(a string) { stopped = append(stopped, a) }))

	require.NoError(t, p.Kill(context.Background(), profile(0)))
	assert.Equal(t, []string{"a"}, stopped)
	require.NoError(t, p.Kill(context.Background(), profile(0)))
	assert.Equal(t, []string{"a", "a"}, stopped, "also when the session was already gone: it is over either way")
}

type failingKill struct{ *fakeTerm }

func (failingKill) KillSession(context.Context, string) error { return errors.New("tmux says no") }

func TestAKillThatFailsDoesNotSayTheSessionEnded(t *testing.T) {
	ft := &fakeTerm{sessions: map[string]bool{"a": true}}
	var stopped []string
	p := New(failingKill{ft}, WithOnStop(func(a string) { stopped = append(stopped, a) }))
	require.Error(t, p.Kill(context.Background(), profile(0)))
	assert.Empty(t, stopped, "the session is still there, so what is tied to it must not be ended")
}

func TestAliveIsTrueOnlyForAnAgentWithASession(t *testing.T) {
	ft := &fakeTerm{sessions: map[string]bool{"a": true}}
	p := New(ft)
	assert.True(t, p.Alive(context.Background(), "a"))
	assert.False(t, p.Alive(context.Background(), "b"))
}

type erroringHas struct{ *fakeTerm }

func (erroringHas) HasSession(context.Context, string) (bool, error) {
	return true, errors.New("tmux unreachable")
}

func TestReleaseIfGoneRequiresConfirmedAbsence(t *testing.T) {
	ft := &fakeTerm{sessions: map[string]bool{"a": true}}
	var stopped []string
	hook := WithOnStop(func(a string) { stopped = append(stopped, a) })
	p := New(ft, hook)
	assert.False(t, p.ReleaseIfGone(t.Context(), "a"))
	assert.False(t, New(erroringHas{ft}, hook).ReleaseIfGone(t.Context(), "b"))
	assert.Empty(t, stopped)
	assert.True(t, p.ReleaseIfGone(t.Context(), "b"))
	assert.Equal(t, []string{"b"}, stopped)
	assert.Empty(t, ft.killed)
}

func TestAnErrorAskingIsNotAlive(t *testing.T) {
	assert.False(t, New(erroringHas{&fakeTerm{}}).Alive(context.Background(), "a"), "a question that cannot be answered is not a yes")
}

var trust = Prompt{About: "trust", Pattern: regexp.MustCompile(`trust this folder\?`), Keys: []string{"Down", "Enter"}}

func TestLaunchAnswersAStartUpQuestionOnceThenWaitsForReady(t *testing.T) {
	ft := &fakeTerm{panes: []string{"loading", "trust this folder?", "trust this folder?", "welcome\nREADY>"}}
	var asked []string
	p := New(ft, WithPollInterval(time.Millisecond), WithSettle(0), WithPrompts(func(prof core.Profile) []Prompt {
		asked = append(asked, prof.Name)
		return []Prompt{trust}
	}))
	require.NoError(t, p.Launch(context.Background(), profile(time.Second)))
	assert.Equal(t, []string{"a:Down,Enter"}, ft.keys, "answered once, though the question stayed up for two polls")
	assert.Equal(t, []string{"a"}, asked)
}

func TestAStartUpQuestionThatComesBackTimesOut(t *testing.T) {
	ft := &fakeTerm{panes: []string{"trust this folder?"}}
	p := New(ft, WithPollInterval(time.Millisecond), WithSettle(0), WithPrompts(func(core.Profile) []Prompt { return []Prompt{trust} }))
	_, ok := AsReadinessError(p.Launch(context.Background(), profile(30*time.Millisecond)))
	assert.True(t, ok, "not ready, as any start that stays at a question")
	assert.Equal(t, []string{"a:Down,Enter"}, ft.keys, "answered once only")
}

func TestAQuestionNotGivenForTheAgentIsNotAnswered(t *testing.T) {
	ft := &fakeTerm{panes: []string{"trust this folder?"}}
	p := New(ft, WithPollInterval(time.Millisecond), WithPrompts(func(core.Profile) []Prompt { return nil }))
	_, ok := AsReadinessError(p.Launch(context.Background(), profile(20*time.Millisecond)))
	assert.True(t, ok)
	assert.Empty(t, ft.keys)

	ft = &fakeTerm{panes: []string{"trust this folder?"}}
	_, ok = AsReadinessError(New(ft, WithPollInterval(time.Millisecond)).Launch(context.Background(), profile(20*time.Millisecond)))
	assert.True(t, ok, "and with no questions given at all")
	assert.Empty(t, ft.keys)
}

func TestAQuestionThatIsNotShownIsNotAnswered(t *testing.T) {
	ft := &fakeTerm{panes: []string{"loading", "still loading", "welcome\nREADY>"}}
	p := New(ft, WithPollInterval(time.Millisecond), WithPrompts(func(core.Profile) []Prompt { return []Prompt{trust} }))
	require.NoError(t, p.Launch(context.Background(), profile(time.Second)))
	assert.Empty(t, ft.keys, "no key is sent to a terminal that never asked")
}

func TestAQuestionIsAnsweredOnlyOnceItHasBeenShownAWhile(t *testing.T) {
	// Shown on one poll only, then gone: drawn and dismissed before it settled.
	ft := &fakeTerm{panes: []string{"trust this folder?", "welcome\nREADY>"}}
	p := New(ft, WithPollInterval(time.Millisecond), WithSettle(time.Hour), WithPrompts(func(core.Profile) []Prompt { return []Prompt{trust} }))
	require.NoError(t, p.Launch(context.Background(), profile(time.Second)))
	assert.Empty(t, ft.keys, "no key before the question has settled")

	ft = &fakeTerm{panes: []string{"loading", "trust this folder?", "trust this folder?", "trust this folder?", "welcome\nREADY>"}}
	p = New(ft, WithPollInterval(5*time.Millisecond), WithSettle(8*time.Millisecond), WithPrompts(func(core.Profile) []Prompt { return []Prompt{trust} }))
	require.NoError(t, p.Launch(context.Background(), profile(time.Second)))
	assert.Equal(t, []string{"a:Down,Enter"}, ft.keys, "answered once it had been shown past the settle time")
}

func TestAnAnswerThatDidNotTakeIsSentAgainUpToItsTries(t *testing.T) {
	again := Prompt{About: "again", Pattern: regexp.MustCompile(`cursor on no`), Keys: []string{"Down"}, Tries: 3}
	ft := &fakeTerm{panes: []string{"cursor on no"}}
	p := New(ft, WithPollInterval(time.Millisecond), WithSettle(3*time.Millisecond), WithPrompts(func(core.Profile) []Prompt { return []Prompt{again} }))
	_, ok := AsReadinessError(p.Launch(context.Background(), profile(100*time.Millisecond)))
	assert.True(t, ok)
	assert.Equal(t, []string{"a:Down", "a:Down", "a:Down"}, ft.keys, "a key that was lost is sent again, three times at most")
}

func TestAnAnswerIsSentAgainOnlyAfterTheSettleTime(t *testing.T) {
	again := Prompt{About: "again", Pattern: regexp.MustCompile(`cursor on no`), Keys: []string{"Down"}, Tries: 3}
	ft := &fakeTerm{panes: []string{"cursor on no"}}
	p := New(ft, WithPollInterval(time.Millisecond), WithSettle(40*time.Millisecond), WithPrompts(func(core.Profile) []Prompt { return []Prompt{again} }))
	_, _ = AsReadinessError(p.Launch(context.Background(), profile(100*time.Millisecond)))
	// The first at 40ms, the next no sooner than 40ms after it: at most two in
	// 100ms, where answering on every poll would use all three tries at once.
	assert.GreaterOrEqual(t, len(ft.keys), 1)
	assert.LessOrEqual(t, len(ft.keys), 2)
}

func TestAQuestionThatGoesAwaySettlesAfreshWhenItComesBack(t *testing.T) {
	q := Prompt{About: "q", Pattern: regexp.MustCompile(`asking`), Keys: []string{"Enter"}}
	// Each poll is a second on this clock: shown for 4, gone for 1, shown for 4.
	panes := []string{"asking", "asking", "asking", "asking", "redrawing", "asking", "asking", "asking", "asking", "welcome\nREADY>"}
	ft := &fakeTerm{panes: panes}
	p := New(ft, WithPollInterval(time.Millisecond), WithSettle(5*time.Second), WithPrompts(func(core.Profile) []Prompt { return []Prompt{q} }))
	at := time.Unix(0, 0)
	p.clock = func() time.Time { at = at.Add(time.Second); return at }
	require.NoError(t, p.Launch(context.Background(), profile(time.Second)))
	assert.Empty(t, ft.keys, "eight seconds shown in all, but never five in a row")
}

func TestLaunchWaitsForBackendReadiness(t *testing.T) {
	ft := &fakeTerm{panes: []string{"READY>"}}
	checks := 0
	p := New(ft, WithPollInterval(time.Millisecond), WithReady(func(prof core.Profile) bool {
		assert.Equal(t, "a", prof.Name)
		checks++
		return checks >= 3
	}))
	require.NoError(t, p.Launch(t.Context(), profile(time.Second)))
	assert.Equal(t, 3, ft.captures)
	assert.Equal(t, 3, checks)
}

func TestLaunchTimesOutWithoutBackendReadiness(t *testing.T) {
	ft := &fakeTerm{panes: []string{"READY>"}}
	p := New(ft, WithPollInterval(time.Millisecond), WithReady(func(core.Profile) bool { return false }))
	re, ok := AsReadinessError(p.Launch(t.Context(), profile(20*time.Millisecond)))
	require.True(t, ok)
	assert.Equal(t, "READY>", re.Pane())
	assert.True(t, ft.sessions["a"])
}
