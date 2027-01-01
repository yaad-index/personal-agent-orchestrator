package daemon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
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

	_, ok := r.Unresponsive("a", time.Time{})
	assert.False(t, ok, "no activity yet: not known to have stopped")
	_, ok = r.Unresponsive("gone", time.Time{})
	assert.False(t, ok)

	reg.Touch("a", now.Add(-10*time.Minute), true)
	_, ok = r.Unresponsive("a", time.Time{})
	assert.False(t, ok, "its transcript is not read up yet, so a call may be running")
	reg.Recovered("a", nil, time.Time{})
	silent, ok := r.Unresponsive("a", time.Time{})
	assert.True(t, ok)
	assert.Equal(t, 10*time.Minute, silent)
	_, ok = r.Unresponsive("a", now.Add(-time.Minute))
	assert.False(t, ok, "recent task progress resets silence")

	reg.Touch("a", now.Add(-9*time.Minute), false)
	_, ok = r.Unresponsive("a", time.Time{})
	assert.False(t, ok, "it wrote within the window")

	now = now.Add(time.Hour)
	reg.CallStarted("a", "c1")
	_, ok = r.Unresponsive("a", time.Time{})
	assert.False(t, ok, "a call still running is not silence")
	reg.CallEnded("a", "c1")

	asked = []string{"b"}
	assert.False(t, r.Asking("a"), "another agent's question")
	_, ok = r.Unresponsive("a", time.Time{})
	assert.True(t, ok)

	asked = append(asked, "a")
	assert.True(t, r.Asking("a"))
	_, ok = r.Unresponsive("a", time.Time{})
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

// callReader reads "call ID" and "result ID" lines. Reading the line its
// during names first has then appended to its transcript.
type callReader struct {
	during map[string]string
	path   string
	once   *sync.Once
}

func (r callReader) Parse(line []byte) ([]core.Entry, error) {
	if then, ok := r.during[string(line)]; ok {
		r.once.Do(func() {
			f, err := os.OpenFile(r.path, os.O_APPEND|os.O_WRONLY, 0o600)
			if err == nil {
				_, _ = f.WriteString(then)
				_ = f.Close()
			}
		})
	}
	kind, id, _ := strings.Cut(string(line), " ")
	switch kind {
	case "call":
		return []core.Entry{{Kind: core.KindToolCall, ToolID: id}}, nil
	case "result":
		return []core.Entry{{Kind: core.KindToolResult, ToolID: id}}, nil
	}
	return []core.Entry{{Kind: core.KindMessage, Text: string(line)}}, nil
}

func TestAOneOffTakenBackMidCallIsNotTakenAsSilent(t *testing.T) {
	now := time.Now()
	reg := registry.New()
	path := filepath.Join(t.TempDir(), "t.jsonl")
	p := core.Profile{Name: "a", Transcript: core.Transcript{Path: path, Format: "calls"}}
	require.NoError(t, reg.AddTemp(p, registry.TempInfo{Created: now.Add(-time.Hour), OneOff: true}))
	require.NoError(t, os.WriteFile(path, []byte("call done\nresult done\ncall long\n"), 0o600))
	written := now.Add(-time.Second)
	require.NoError(t, os.Chtimes(path, written, written))

	r := taskResponsiveness{asking: func() []string { return nil }, reg: reg, after: 10 * time.Minute, now: func() time.Time { return now }}
	_, ok := r.Unresponsive("a", time.Time{})
	assert.False(t, ok, "not read up yet")

	f := &followers{ctx: t.Context(), seen: map[string]context.CancelFunc{}, reg: reg, formats: transcriptReaders{"calls": callReader{}}, poll: time.Millisecond}
	f.Follow(p)
	defer f.shutdown()
	require.Eventually(t, func() bool { return reg.ActivityKnown("a") }, 5*time.Second, time.Millisecond)
	assert.True(t, reg.Calling("a"), "the call it started before the restart still runs")
	_, ok = r.Unresponsive("a", time.Time{})
	assert.False(t, ok)

	reg.CallEnded("a", "long")
	at, _ := reg.LastActive("a")
	assert.True(t, written.Equal(at), "its last write, not its creation")
	silent, ok := r.Unresponsive("a", time.Time{})
	assert.False(t, ok)
	assert.Equal(t, time.Second, silent)
}

func TestOpenCalls(t *testing.T) {
	var open []string
	for _, e := range []core.Entry{
		{Kind: core.KindToolCall, ToolID: "a"},
		{Kind: core.KindToolCall, ToolID: "b"},
		{Kind: core.KindToolCall, ToolID: "a"},
		{Kind: core.KindToolCall},
		{Kind: core.KindMessage, ToolID: "b"},
		{Kind: core.KindToolResult, ToolID: "a"},
	} {
		open = openCalls(open, e)
	}
	assert.Equal(t, []string{"b"}, open)
}

// operatorWait is a one-off with a 1m threshold that last wrote at start,
// on a clock the test moves.
type operatorWait struct {
	reg   *registry.Registry
	gates *gate.Pending
	menus *prompt.Pending
	r     taskResponsiveness
	now   time.Time
	mu    sync.Mutex
}

func newOperatorWait(t *testing.T) *operatorWait {
	w := &operatorWait{reg: registry.New(), now: time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)}
	require.NoError(t, w.reg.AddTemp(core.Profile{Name: "a"}, registry.TempInfo{OneOff: true}))
	w.reg.Recovered("a", nil, w.now)
	quiet := gate.NotifyFunc(func(context.Context, string) error { return nil })
	w.gates, w.menus = gate.NewPending(quiet), prompt.NewPending(quiet)
	w.gates.OnSettled(answeredAt(w.reg, w.clock))
	w.menus.OnSettled(answeredAt(w.reg, w.clock))
	w.r = taskResponsiveness{asking: askingAgents(w.gates, w.menus), reg: w.reg, after: time.Minute, now: w.clock}
	return w
}

func (w *operatorWait) clock() time.Time {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.now
}

func (w *operatorWait) wait(d time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.now = w.now.Add(d)
}

func (w *operatorWait) unresponsive() bool {
	_, ok := w.r.Unresponsive("a", time.Time{})
	return ok
}

func TestTimeWaitingOnAMenuIsNotSilence(t *testing.T) {
	w := newOperatorWait(t)
	applying, release := make(chan struct{}), make(chan struct{})
	asked := make(chan error, 1)
	go func() {
		asked <- w.menus.Ask(t.Context(), prompt.Question{Agent: "a", Parsed: true, Menu: prompt.Menu{Options: []string{"yes"}}, Apply: func(context.Context, prompt.Choice) error {
			close(applying)
			<-release
			return nil
		}})
	}()
	require.Eventually(t, func() bool { return len(w.menus.List()) == 1 }, 5*time.Second, time.Millisecond)
	w.wait(90 * time.Second)
	assert.False(t, w.unresponsive(), "held by the operator")

	answered := make(chan error, 1)
	go func() { answered <- w.menus.Answer(t.Context(), w.menus.List()[0].ID, prompt.Choice{Option: 0}) }()
	<-applying
	assert.False(t, w.unresponsive(), "the answer is still being carried out")
	close(release)
	require.NoError(t, <-answered)
	require.NoError(t, <-asked)
	assert.Empty(t, w.menus.List())
	assert.False(t, w.unresponsive(), "silence starts afresh once the question settles")
	w.wait(59 * time.Second)
	assert.False(t, w.unresponsive())
	w.wait(time.Second)
	assert.True(t, w.unresponsive())
}

func TestAMenuThatTimesOutStartsSilenceAfresh(t *testing.T) {
	w := newOperatorWait(t)
	ctx, cancel := context.WithCancel(t.Context())
	asked := make(chan error, 1)
	go func() { asked <- w.menus.Ask(ctx, prompt.Question{Agent: "a"}) }()
	require.Eventually(t, func() bool { return len(w.menus.List()) == 1 }, 5*time.Second, time.Millisecond)
	w.wait(90 * time.Second)
	cancel()
	<-asked
	assert.Empty(t, w.menus.List())
	assert.False(t, w.unresponsive())
}

func TestADeniedGateQuestionStartsSilenceAfresh(t *testing.T) {
	w := newOperatorWait(t)
	asked := make(chan struct{})
	go func() {
		_, _ = w.gates.Ask(t.Context(), gate.Request{Agent: "a", Tool: "Bash"}, "{}")
		close(asked)
	}()
	require.Eventually(t, func() bool { return len(w.gates.List()) == 1 }, 5*time.Second, time.Millisecond)
	w.wait(90 * time.Second)
	require.NoError(t, w.gates.Answer(access.Operator, w.gates.List()[0].ID, gate.Answer{}))
	assert.False(t, w.unresponsive(), "answered, and its asker not yet told")
	<-asked
	assert.False(t, w.unresponsive())
	w.wait(time.Minute)
	assert.True(t, w.unresponsive())
}

func TestCallsWrittenWhileATranscriptIsReadUpAreNotLost(t *testing.T) {
	reg := registry.New()
	path := filepath.Join(t.TempDir(), "t.jsonl")
	p := core.Profile{Name: "a", Transcript: core.Transcript{Path: path, Format: "calls"}}
	require.NoError(t, reg.AddTemp(p, registry.TempInfo{OneOff: true}))
	require.NoError(t, os.WriteFile(path, []byte("call long\n"), 0o600))
	written := time.Now().Add(-time.Hour)
	require.NoError(t, os.Chtimes(path, written, written))

	// The long call ends and another starts while the backlog is read.
	rd := callReader{during: map[string]string{"call long": "result long\ncall later\n"}, path: path, once: &sync.Once{}}
	f := &followers{ctx: t.Context(), seen: map[string]context.CancelFunc{}, reg: reg, formats: transcriptReaders{"calls": rd}, poll: time.Millisecond, views: &views{}, layer: comm.New(nil, nil)}
	f.Follow(p)
	defer f.shutdown()
	require.Eventually(t, func() bool {
		at, _ := reg.LastActive("a")
		return reg.ActivityKnown("a") && at.After(written.Add(time.Minute)) && reg.Calling("a")
	}, 5*time.Second, time.Millisecond, "the lines written during the read are read live, and the call started then still runs")
	reg.CallEnded("a", "later")
	assert.False(t, reg.Calling("a"), "the call that ended during the read does not hold it")
}

// tappedReader is a live reader that counts the "tokens" lines it reads,
// as a budget reader reports its figures.
type tappedReader struct {
	callReader
	read *atomic.Int32
}

func (r tappedReader) Parse(line []byte) ([]core.Entry, error) {
	if string(line) == "tokens" {
		r.read.Add(1)
	}
	return r.callReader.Parse(line)
}

func TestATranscriptReadUpReportsNoFigures(t *testing.T) {
	reg := registry.New()
	path := filepath.Join(t.TempDir(), "t.jsonl")
	p := core.Profile{Name: "a", Transcript: core.Transcript{Path: path, Format: "calls"}}
	require.NoError(t, reg.AddTemp(p, registry.TempInfo{OneOff: true}))
	require.NoError(t, os.WriteFile(path, []byte("call long\ntokens\n"), 0o600))

	var read atomic.Int32
	f := &followers{ctx: t.Context(), seen: map[string]context.CancelFunc{}, reg: reg, formats: transcriptReaders{"calls": callReader{}}, poll: time.Millisecond, views: &views{}, layer: comm.New(nil, nil),
		budgetReader: func(core.Profile) core.TranscriptReader { return tappedReader{read: &read} }}
	f.Follow(p)
	defer f.shutdown()
	require.Eventually(t, func() bool { return reg.ActivityKnown("a") }, 5*time.Second, time.Millisecond)
	assert.True(t, reg.Calling("a"), "the call is recovered")
	assert.Zero(t, read.Load(), "a figure already in the transcript is not reported")

	f2, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = f2.WriteString("tokens\n")
	require.NoError(t, err)
	require.NoError(t, f2.Close())
	require.Eventually(t, func() bool { return read.Load() == 1 }, 5*time.Second, time.Millisecond, "a live one is")
}

func TestConfiguredAgentSilenceAfterTranscriptRecovery(t *testing.T) {
	reg := registry.New()
	path := filepath.Join(t.TempDir(), "t.jsonl")
	p := core.Profile{Name: "a", Transcript: core.Transcript{Path: path, Format: "calls"}}
	require.NoError(t, reg.AddTemp(p, registry.TempInfo{}))
	require.NoError(t, os.WriteFile(path, []byte("call long\n"), 0o600))
	now := time.Now().Add(time.Hour)
	r := taskResponsiveness{asking: func() []string { return nil }, reg: reg, after: 30 * time.Minute, now: func() time.Time { return now }}
	f := &followers{ctx: t.Context(), seen: map[string]context.CancelFunc{}, reg: reg, formats: transcriptReaders{"calls": callReader{}}, poll: time.Millisecond}
	f.Follow(p)
	defer f.shutdown()
	require.Eventually(t, func() bool { return reg.ActivityKnown("a") }, 5*time.Second, time.Millisecond)
	progress := now.Add(-r.after)
	_, ok := r.Unresponsive("a", progress)
	assert.False(t, ok, "the recovered call is running")
	reg.CallEnded("a", "long")
	silent, ok := r.Unresponsive("a", progress)
	assert.True(t, ok)
	assert.Equal(t, r.after, silent)
}
