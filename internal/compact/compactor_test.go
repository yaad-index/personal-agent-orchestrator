package compact

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// env is a node with one agent whose window is 100 tokens, so tokens are
// percent.
type env struct {
	mu                        sync.Mutex
	u                         Usage
	has                       bool
	quiet, gate, menu, paneOn bool
	events                    []string
	// onNotice and onSend run, with mu held, as the agent's answer.
	onNotice, onSend   func(e *env)
	noticeErr, sendErr error
	holding            bool
}

func (e *env) read(r core.ContextReading) {
	e.u = Usage{ContextReading: r, Window: 100, Seq: e.u.Seq + 1}
	e.has = true
}

func (e *env) Usage(string) (Usage, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.u, e.has
}
func (e *env) Quiet(string) bool     { e.mu.Lock(); defer e.mu.Unlock(); return e.quiet }
func (e *env) GateAsked(string) bool { e.mu.Lock(); defer e.mu.Unlock(); return e.gate }
func (e *env) MenuAsked(string) bool { e.mu.Lock(); defer e.mu.Unlock(); return e.menu }
func (e *env) Blocked(context.Context, string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.paneOn
}

func (e *env) Notice(_ context.Context, _, text string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.noticeErr != nil {
		return e.noticeErr
	}
	e.events = append(e.events, "notice: "+text)
	if e.onNotice != nil {
		e.onNotice(e)
	}
	return nil
}

func (e *env) Send(_ context.Context, _, command string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.sendErr != nil {
		return e.sendErr
	}
	held := "unheld"
	if e.holding {
		held = "held"
	}
	e.events = append(e.events, "send: "+command+" ("+held+")")
	if e.onSend != nil {
		e.onSend(e)
	}
	return nil
}

func (e *env) Hold(string) func() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.holding = true
	e.events = append(e.events, "hold")
	return func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.holding = false
		e.events = append(e.events, "release")
	}
}

func (e *env) got() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.events...)
}

func profile(prep string) core.Profile {
	return core.Profile{Name: "a", Compact: core.CompactHowTo{Reader: "test", Window: 100, Command: "/compact"},
		CompactPolicy: core.CompactPolicy{OK: 50, Must: 80, Prep: prep}}
}

// clock moves a minute on each look, so a timeout of n minutes passes after n
// looks however fast the test runs.
func clock() func() time.Time {
	var n atomic.Int64
	start := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	return func() time.Time { return start.Add(time.Duration(n.Add(1)) * time.Minute) }
}

type sink struct {
	mu    sync.Mutex
	recs  []Record
	tells []string
}

func (s *sink) log(r Record) { s.mu.Lock(); defer s.mu.Unlock(); s.recs = append(s.recs, r) }
func (s *sink) tell(_, text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tells = append(s.tells, text)
}

func compactor(e *env, s *sink) *Compactor {
	return &Compactor{Env: e, Log: s.log, Tell: s.tell, Every: time.Millisecond, PrepTimeout: 3 * time.Minute, CompactTimeout: 3 * time.Minute, Now: clock()}
}

func TestACompactionStartsWhenIdleInTheOKZoneOrAtTheLimit(t *testing.T) {
	e := &env{}
	c := compactor(e, &sink{})
	p := profile("")
	at := func(tokens int, quiet bool) (Trigger, bool) {
		e.quiet = quiet
		return c.due(p, Usage{ContextReading: core.ContextReading{Tokens: tokens}, Window: 100})
	}
	_, ok := at(49, true)
	assert.False(t, ok, "below the ok threshold nothing is due")
	_, ok = at(60, false)
	assert.False(t, ok, "in the ok zone a busy agent is left to work")
	tr, ok := at(50, true)
	assert.True(t, ok)
	assert.Equal(t, Idle, tr, "the ok zone starts at its threshold")
	tr, ok = at(80, false)
	assert.True(t, ok)
	assert.Equal(t, Due, tr, "at the limit, idle or not")
	tr, _ = at(95, true)
	assert.Equal(t, Due, tr)
}

func TestNothingIsSentWhileAQuestionIsPendingOrThePaneIsBlocked(t *testing.T) {
	for name, set := range map[string]func(*env){
		"a gate question": func(e *env) { e.gate = true },
		"a menu question": func(e *env) { e.menu = true },
		"a blocked pane":  func(e *env) { e.paneOn = true },
	} {
		e := &env{}
		assert.True(t, compactor(e, &sink{}).clear(context.Background(), "a"))
		set(e)
		assert.False(t, compactor(e, &sink{}).clear(context.Background(), "a"), name+" alone is enough")
	}
}

func TestAPreparedCompactionRunsInItsFixedOrder(t *testing.T) {
	e := &env{onNotice: func(e *env) {
		e.read(core.ContextReading{Tokens: 66}) // a tool call of the prep turn
		e.read(core.ContextReading{Tokens: 68, TurnEnded: true})
	}, onSend: func(e *env) { e.read(core.ContextReading{Tokens: 9, Compacted: true}) }}
	e.read(core.ContextReading{Tokens: 65, TurnEnded: true})
	s := &sink{}
	c := compactor(e, s)

	_, stuck := c.run(context.Background(), profile("write your notes"), Idle, e.u)
	assert.False(t, stuck)
	assert.Equal(t, []string{"notice: write your notes", "hold", "send: /compact (held)", "release"}, e.got(),
		"prep as a notice, its turn ends, then the command with other deliveries held, released once done")
	require.Len(t, s.recs, 1)
	r := s.recs[0]
	assert.Equal(t, Record{Agent: "a", Started: r.Started, Trigger: Idle, Prepped: true, Before: 65, After: 9, Done: true}, r)
	assert.Contains(t, r.String(), "compacted (idle, after a prep turn)")
	assert.Contains(t, r.String(), "65.0% -> 9.0%")
	assert.Empty(t, s.tells, "a compaction that completes tells no one")
}

func TestUsageBelowTheOKThresholdAlsoShowsTheCompactionDone(t *testing.T) {
	e := &env{onSend: func(e *env) { e.read(core.ContextReading{Tokens: 30, TurnEnded: true}) }}
	e.read(core.ContextReading{Tokens: 85})
	s := &sink{}
	_, stuck := compactor(e, s).run(context.Background(), profile(""), Due, e.u)
	assert.False(t, stuck)
	require.Len(t, s.recs, 1)
	assert.True(t, s.recs[0].Done)
	assert.False(t, s.recs[0].Prepped, "no prep prompt, no prep turn")
	assert.Equal(t, []string{"hold", "send: /compact (held)", "release"}, e.got())
}

func TestAnOKZoneCompactionStopsWhenItsPrepTurnDoesNotEnd(t *testing.T) {
	e := &env{onNotice: func(e *env) { e.read(core.ContextReading{Tokens: 70}) }}
	e.read(core.ContextReading{Tokens: 65, TurnEnded: true})
	s := &sink{}
	_, stuck := compactor(e, s).run(context.Background(), profile("notes"), Idle, e.u)
	assert.False(t, stuck, "tried again the next time the agent is idle in the zone")
	assert.Equal(t, []string{"notice: notes"}, e.got(), "no compact command")
	assert.Empty(t, s.recs)
	assert.Empty(t, s.tells)
}

func TestAMustLimitCompactionGoesOnWhenItsPrepTurnDoesNotEnd(t *testing.T) {
	e := &env{onSend: func(e *env) { e.read(core.ContextReading{Tokens: 5, Compacted: true}) }}
	e.read(core.ContextReading{Tokens: 90})
	s := &sink{}
	_, stuck := compactor(e, s).run(context.Background(), profile("notes"), Due, e.u)
	assert.False(t, stuck)
	assert.Equal(t, []string{"notice: notes", "hold", "send: /compact (held)", "release"}, e.got())
	require.Len(t, s.recs, 1)
	assert.True(t, s.recs[0].Done)
}

func TestEachSendIsPrecededByTheCheck(t *testing.T) {
	e := &env{gate: true}
	e.read(core.ContextReading{Tokens: 90})
	s := &sink{}
	_, stuck := compactor(e, s).run(context.Background(), profile("notes"), Due, e.u)
	assert.False(t, stuck, "a must-limit compaction waits")
	assert.Empty(t, e.got(), "no prep prompt is sent while a gate question is pending")

	e = &env{onNotice: func(e *env) {
		e.read(core.ContextReading{Tokens: 70, TurnEnded: true})
		e.menu = true // the prep turn stopped at a menu
	}}
	e.read(core.ContextReading{Tokens: 65, TurnEnded: true})
	_, stuck = compactor(e, s).run(context.Background(), profile("notes"), Idle, e.u)
	assert.False(t, stuck)
	assert.Equal(t, []string{"notice: notes"}, e.got(), "no compact command while a menu question is pending")
	assert.Empty(t, s.recs)
}

func TestACompactionNotSeenTellsTheOperatorOnceAndIsNotRetriedUntilUsageMoves(t *testing.T) {
	e := &env{}
	e.read(core.ContextReading{Tokens: 90})
	s := &sink{}
	c := compactor(e, s)
	c.CompactTimeout = 2 * time.Minute
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); c.Watch(ctx, profile("")) }()
	defer func() { cancel(); <-done }()

	sends := func() int {
		n := 0
		for _, ev := range e.got() {
			if ev == "send: /compact (held)" {
				n++
			}
		}
		return n
	}
	require.Eventually(t, func() bool { return sends() == 1 && len(e.got()) == 3 }, 5*time.Second, time.Millisecond)
	assert.Equal(t, []string{"hold", "send: /compact (held)", "release"}, e.got(), "deliveries go again once it is given up on")
	assert.Never(t, func() bool { return sends() > 1 }, 50*time.Millisecond, time.Millisecond, "a backend that did not compact is not sent the command again")
	s.mu.Lock()
	require.Len(t, s.tells, 1)
	assert.Contains(t, s.tells[0], "was not seen")
	require.Len(t, s.recs, 1)
	assert.False(t, s.recs[0].Done)
	assert.Contains(t, s.recs[0].String(), "was not seen to complete")
	s.mu.Unlock()

	e.mu.Lock()
	e.read(core.ContextReading{Tokens: 90})
	e.mu.Unlock()
	assert.Never(t, func() bool { return sends() > 1 }, 30*time.Millisecond, time.Millisecond, "a new reading at the same usage has not moved")
	e.mu.Lock()
	e.read(core.ContextReading{Tokens: 92})
	e.mu.Unlock()
	require.Eventually(t, func() bool { return sends() == 2 }, 5*time.Second, time.Millisecond, "tried again once its usage moved")
}

func TestASendThatFailsIsNotRetriedUntilUsageMoves(t *testing.T) {
	e := &env{sendErr: errors.New("pane gone")}
	e.read(core.ContextReading{Tokens: 90})
	s := &sink{}
	tokens, stuck := compactor(e, s).run(context.Background(), profile(""), Due, e.u)
	assert.True(t, stuck)
	assert.Equal(t, 90, tokens)
	assert.Equal(t, []string{"hold", "release"}, e.got(), "held deliveries go again")
	require.Len(t, s.tells, 1)
	assert.Contains(t, s.tells[0], "could not be sent its compact command")

	e = &env{noticeErr: errors.New("pane gone")}
	e.read(core.ContextReading{Tokens: 60})
	s = &sink{}
	tokens, stuck = compactor(e, s).run(context.Background(), profile("notes"), Idle, e.u)
	assert.True(t, stuck)
	assert.Equal(t, 60, tokens)
	assert.Empty(t, e.got())
	assert.Empty(t, s.tells, "nothing was sent to compact")
}

func TestAnAgentWithoutAPolicyIsNotWatched(t *testing.T) {
	e := &env{}
	e.read(core.ContextReading{Tokens: 99})
	e.quiet = true
	c := compactor(e, &sink{})
	p := profile("")
	p.CompactPolicy = core.CompactPolicy{}
	returned := make(chan struct{})
	go func() { c.Watch(context.Background(), p); close(returned) }()
	select {
	case <-returned:
	case <-time.After(5 * time.Second):
		t.Fatal("an agent with no policy is watched")
	}
	p = profile("")
	p.Compact = core.CompactHowTo{}
	c.Watch(context.Background(), p)
	assert.Empty(t, e.got())
}

func TestAMustLimitCompactionWaitsOutABlockedPane(t *testing.T) {
	e := &env{paneOn: true, onSend: func(e *env) { e.read(core.ContextReading{Tokens: 5, Compacted: true}) }}
	e.read(core.ContextReading{Tokens: 90})
	s := &sink{}
	c := compactor(e, s)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); c.Watch(ctx, profile("")) }()
	defer func() { cancel(); <-done }()

	assert.Never(t, func() bool { return len(e.got()) > 0 }, 30*time.Millisecond, time.Millisecond)
	e.mu.Lock()
	e.paneOn = false
	e.mu.Unlock()
	require.Eventually(t, func() bool { return len(e.got()) == 3 }, 5*time.Second, time.Millisecond)
	assert.Never(t, func() bool { return len(e.got()) > 3 }, 30*time.Millisecond, time.Millisecond, "below the ok threshold after, nothing more is due")
	s.mu.Lock()
	defer s.mu.Unlock()
	require.Len(t, s.recs, 1)
	assert.Equal(t, Due, s.recs[0].Trigger)
}

func TestAnIdleCompactionWaitsForTheAgentToGoQuiet(t *testing.T) {
	e := &env{onSend: func(e *env) { e.read(core.ContextReading{Tokens: 5, Compacted: true}) }}
	e.read(core.ContextReading{Tokens: 60, TurnEnded: true})
	s := &sink{}
	c := compactor(e, s)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); c.Watch(ctx, profile("")) }()
	defer func() { cancel(); <-done }()

	assert.Never(t, func() bool { return len(e.got()) > 0 }, 30*time.Millisecond, time.Millisecond, "a busy agent in the ok zone is left to work")
	e.mu.Lock()
	e.quiet = true
	e.mu.Unlock()
	require.Eventually(t, func() bool { return len(e.got()) == 3 }, 5*time.Second, time.Millisecond)
	s.mu.Lock()
	defer s.mu.Unlock()
	require.Len(t, s.recs, 1)
	assert.Equal(t, Idle, s.recs[0].Trigger)
}

func TestOnlyAReadingAfterTheCommandShowsTheCompactionDone(t *testing.T) {
	// The backend compacted on its own, but its summary left usage at the
	// limit: that reading came before the command and does not answer it.
	e := &env{}
	e.read(core.ContextReading{Tokens: 85, Compacted: true})
	s := &sink{}
	_, stuck := compactor(e, s).run(context.Background(), profile(""), Due, e.u)
	assert.True(t, stuck)
	require.Len(t, s.recs, 1)
	assert.False(t, s.recs[0].Done)

	// Nor does a reading of the prep turn, even one below the threshold.
	e = &env{onNotice: func(e *env) { e.read(core.ContextReading{Tokens: 40, TurnEnded: true}) }}
	e.read(core.ContextReading{Tokens: 85})
	s = &sink{}
	_, stuck = compactor(e, s).run(context.Background(), profile("notes"), Due, e.u)
	assert.True(t, stuck)
	require.Len(t, s.recs, 1)
	assert.False(t, s.recs[0].Done)
}

func TestTheBackendsOwnRecordShowsTheCompactionDoneAboveTheThreshold(t *testing.T) {
	e := &env{onSend: func(e *env) { e.read(core.ContextReading{Tokens: 60, Compacted: true}) }}
	e.read(core.ContextReading{Tokens: 85})
	s := &sink{}
	tokens, pause := compactor(e, s).run(context.Background(), profile(""), Due, e.u)
	assert.True(t, pause, "do not repeat a successful compact on the same high reading")
	assert.Equal(t, 60, tokens)
	require.Len(t, s.recs, 1)
	assert.True(t, s.recs[0].Done)
	assert.InDelta(t, 60.0, s.recs[0].After, 1e-9)
}

func TestStoppingMidCompactionIsNotAFailedCompaction(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	e := &env{onSend: func(*env) { cancel() }}
	e.read(core.ContextReading{Tokens: 90})
	s := &sink{}
	_, stuck := compactor(e, s).run(ctx, profile(""), Due, e.u)
	assert.False(t, stuck)
	assert.Equal(t, []string{"hold", "send: /compact (held)", "release"}, e.got(), "held deliveries still go")
	assert.Empty(t, s.recs, "no record of a compaction that was not waited out")
	assert.Empty(t, s.tells, "no one is told of a failure that was a stop")

	ctx, cancel = context.WithCancel(context.Background())
	e = &env{onNotice: func(*env) { cancel() }}
	e.read(core.ContextReading{Tokens: 90})
	_, stuck = compactor(e, s).run(ctx, profile("notes"), Due, e.u)
	assert.False(t, stuck)
	assert.Equal(t, []string{"notice: notes"}, e.got(), "a must-limit compaction does not go on past a stop during its prep turn")
	assert.Empty(t, s.recs)
	assert.Empty(t, s.tells)
}

func TestCompactionBetweenPolls(t *testing.T) {
	var gauge Gauge
	record := func(r core.ContextReading) Usage {
		gauge.Record("a", 100, r)
		u, _ := gauge.Latest("a")
		return u
	}
	e := &env{}
	e.u = record(core.ContextReading{Tokens: 90})
	e.has = true
	e.onSend = func(e *env) {
		record(core.ContextReading{Compacted: true})
		record(core.ContextReading{Tokens: 75})
		e.u = record(core.ContextReading{TurnEnded: true})
	}
	s := &sink{}
	c := compactor(e, s)
	tokens, pause := c.run(t.Context(), profile(""), Due, e.u)
	require.Len(t, s.recs, 1)
	require.True(t, s.recs[0].Done)
	require.Empty(t, s.tells)
	require.True(t, pause)
	require.Equal(t, 75, tokens)
	require.Equal(t, 75.0, s.recs[0].After)
	require.True(t, e.u.TurnEnded)
	before := e.u
	e.u = record(core.ContextReading{Compacted: true})
	e.onSend = func(e *env) { e.u = record(core.ContextReading{Tokens: 82}) }
	c.run(t.Context(), profile(""), Idle, before)
	require.Len(t, s.recs, 2)
	require.False(t, s.recs[1].Done, "an earlier boundary cannot complete another command")
	require.Len(t, s.tells, 1)
	gauge.Forget("a")
	require.Zero(t, record(core.ContextReading{Tokens: 90}).lastCompact)
}
