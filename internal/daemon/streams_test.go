package daemon

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/compact"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/msgstore"
	"github.com/yaad-index/personal-agent-orchestrator/internal/reach"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/route"
	"github.com/yaad-index/personal-agent-orchestrator/internal/temp"
)

type recChannel struct {
	name    string
	mu      sync.Mutex
	got     []core.Message
	sendErr error
}

func (c *recChannel) Name() string { return c.name }
func (c *recChannel) Send(_ context.Context, m core.Message) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sendErr != nil {
		return c.sendErr
	}
	c.got = append(c.got, m)
	return nil
}
func (c *recChannel) texts() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, m := range c.got {
		out = append(out, m.Text)
	}
	return out
}

type streamRig struct {
	sc         *streamControl
	dir        string
	layer      *comm.Layer
	reg        *registry.Registry
	local      *recChannel
	other      *recChannel
	transcript string
}

func newStreamRig(t *testing.T) *streamRig {
	t.Helper()
	dir := t.TempDir()
	r := &streamRig{transcript: filepath.Join(dir, "bee.jsonl"), local: &recChannel{name: "local"}, other: &recChannel{name: "chat"}}
	require.NoError(t, os.WriteFile(r.transcript, nil, 0o600))
	r.reg = registry.New()
	require.NoError(t, r.reg.AddTemp(core.Profile{Name: "bee", User: "alice", Transcript: core.Transcript{Format: "claude-code", Path: r.transcript}}, registry.TempInfo{}))
	st, err := msgstore.Open(filepath.Join(dir, "m.db"), 100)
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })
	r.layer = comm.New(st, route.New(r.reg, nil, nil))
	r.layer.AddChannel(r.local)
	r.layer.AddChannel(r.other)
	v := newViews()
	r.dir = dir
	saved, err := loadSavedStreams(filepath.Join(dir, "streams.json"))
	require.NoError(t, err)
	r.sc = &streamControl{layer: r.layer, reg: r.reg, views: v, level: 1, saved: saved,
		send: func(ctx context.Context, agent string, m core.Message) error {
			_, err := r.layer.Send(ctx, agent, m)
			return err
		}}
	return r
}

func (r *streamRig) say(t *testing.T, text string) {
	t.Helper()
	m := core.Message{Sender: "bee", Kind: core.MessageContent, Text: text}
	if r.sc.views.hold("bee", m) {
		return
	}
	_, err := r.layer.Send(context.Background(), "bee", m)
	require.NoError(t, err)
}

func (r *streamRig) write(t *testing.T, lines ...string) {
	t.Helper()
	f, err := os.OpenFile(r.transcript, os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	for _, l := range lines {
		_, err := f.WriteString(l + "\n")
		require.NoError(t, err)
	}
}

func TestSetStreamBindsTheOutputAndRemembersTheViewAndClearingForgetsIt(t *testing.T) {
	r := newStreamRig(t)
	require.NoError(t, r.sc.SetStream("bee", instanceOf(r.sc, "bee"), "chat", 3, "alice"))
	ch, bound := r.layer.Bound("bee")
	assert.True(t, bound)
	assert.Equal(t, "chat", ch)
	level, viewer := r.sc.views.info("bee")
	assert.Equal(t, 3, level)
	assert.Equal(t, "alice", viewer)
	assert.Equal(t, 3, r.sc.views.level("bee", 1))
	assert.Equal(t, 1, r.sc.views.level("other", 1), "an agent with no view is rendered at the node's level")

	r.say(t, "hello")
	assert.Equal(t, []string{"hello"}, r.other.texts(), "only the channel it is bound to")
	assert.Empty(t, r.local.texts())

	require.NoError(t, r.sc.SetStream("bee", instanceOf(r.sc, "bee"), "", 0, ""))
	_, bound = r.layer.Bound("bee")
	assert.False(t, bound)
	level, viewer = r.sc.views.info("bee")
	assert.Zero(t, level)
	assert.Empty(t, viewer)
	r.say(t, "again")
	assert.Equal(t, []string{"again"}, r.local.texts(), "every channel again")
}

func TestSetStreamRefusesWhatItCannotDoAndChangesNothing(t *testing.T) {
	r := newStreamRig(t)
	require.NoError(t, r.sc.SetStream("bee", instanceOf(r.sc, "bee"), "chat", 2, "alice"))

	assert.ErrorIs(t, r.sc.SetStream("nobody", instanceOf(r.sc, "nobody"), "chat", 1, "x"), temp.ErrNotFound)
	assert.ErrorIs(t, r.sc.SetStream("bee", instanceOf(r.sc, "bee"), "no-such-channel", 1, "x"), temp.ErrBadRequest)
	assert.ErrorIs(t, r.sc.SetStream("bee", instanceOf(r.sc, "bee"), "chat", -1, "x"), temp.ErrBadRequest)

	ch, _ := r.layer.Bound("bee")
	assert.Equal(t, "chat", ch)
	level, viewer := r.sc.views.info("bee")
	assert.Equal(t, 2, level)
	assert.Equal(t, "alice", viewer, "a refused request leaves the stream as it was")
}

func TestAPausedViewHoldsOutputAndResumeSendsItInOrderBeforeLiveOutput(t *testing.T) {
	r := newStreamRig(t)
	require.NoError(t, r.sc.SetStream("bee", instanceOf(r.sc, "bee"), "chat", 0, "alice"))
	require.NoError(t, r.sc.Pause("bee", instanceOf(r.sc, "bee"), "alice"))
	r.say(t, "one")
	r.say(t, "two")
	assert.Empty(t, r.other.texts(), "held while paused")

	// Output that arrives while the held part is going out goes after it.
	first := true
	r.sc.send = func(ctx context.Context, agent string, m core.Message) error {
		if first {
			first = false
			r.say(t, "three")
		}
		_, err := r.layer.Send(ctx, agent, m)
		return err
	}
	require.NoError(t, r.sc.Resume(context.Background(), "bee", instanceOf(r.sc, "bee"), "alice"))
	assert.Equal(t, []string{"one", "two", "three"}, r.other.texts())

	r.say(t, "four")
	assert.Equal(t, []string{"one", "two", "three", "four"}, r.other.texts(), "live again")
	require.NoError(t, r.sc.Resume(context.Background(), "bee", instanceOf(r.sc, "bee"), "alice"), "resuming a view that is not paused is not an error")
}

func TestAViewIsForItsViewerOnly(t *testing.T) {
	r := newStreamRig(t)
	require.NoError(t, r.sc.SetStream("bee", instanceOf(r.sc, "bee"), "chat", 0, "alice"))
	for _, err := range []error{
		r.sc.Pause("bee", instanceOf(r.sc, "bee"), "bob"),
		r.sc.Resume(context.Background(), "bee", instanceOf(r.sc, "bee"), "bob"),
		r.sc.Backtrack(context.Background(), "bee", instanceOf(r.sc, "bee"), "bob", 3, 0),
	} {
		assert.ErrorIs(t, err, errViewer)
	}
	r.say(t, "x")
	assert.Equal(t, []string{"x"}, r.other.texts(), "bob's pause did not take")
	require.NoError(t, r.sc.Pause("bee", instanceOf(r.sc, "bee"), "alice"))

	assert.ErrorIs(t, r.sc.Pause("nobody", instanceOf(r.sc, "nobody"), "alice"), temp.ErrNotFound)
}

func TestAPauseThatFillsDropsTheOldestAndTellsTheViewerOnResume(t *testing.T) {
	r := newStreamRig(t)
	require.NoError(t, r.sc.SetStream("bee", instanceOf(r.sc, "bee"), "chat", 0, "alice"))
	require.NoError(t, r.sc.Pause("bee", instanceOf(r.sc, "bee"), "alice"))
	for i := 0; i < maxHeld+5; i++ {
		r.say(t, fmt.Sprintf("m%d", i))
	}
	require.NoError(t, r.sc.Resume(context.Background(), "bee", instanceOf(r.sc, "bee"), "alice"))
	got := r.other.texts()
	require.Len(t, got, maxHeld+1)
	assert.Contains(t, got[0], "5 earlier message(s) were not kept")
	assert.Equal(t, "m5", got[1], "the oldest five were let go")
	assert.Equal(t, fmt.Sprintf("m%d", maxHeld+4), got[len(got)-1])
}

func TestResumeRetriesDroppedNoticeAndHeldBatch(t *testing.T) {
	r := newStreamRig(t)
	require.NoError(t, r.sc.SetStream("bee", instanceOf(r.sc, "bee"), "chat", 0, "alice"))
	require.NoError(t, r.sc.Pause("bee", instanceOf(r.sc, "bee"), "alice"))
	for i := 0; i < maxHeld+2; i++ {
		r.say(t, fmt.Sprintf("m%d", i))
	}
	r.other.sendErr = fmt.Errorf("notice unavailable")
	require.Error(t, r.sc.Resume(t.Context(), "bee", instanceOf(r.sc, "bee"), "alice"))
	require.Empty(t, r.other.texts())
	r.other.sendErr = nil
	require.NoError(t, r.sc.Resume(t.Context(), "bee", instanceOf(r.sc, "bee"), "alice"))
	got := r.other.texts()
	require.Len(t, got, maxHeld+1)
	assert.Contains(t, got[0], "2 earlier message(s) were not kept")
	for i, text := range got[1:] {
		assert.Equal(t, fmt.Sprintf("m%d", i+2), text)
	}
}

func TestBacktrackShowsTheRecentPastAtTheLevelAskedForTheViewerAlone(t *testing.T) {
	r := newStreamRig(t)
	require.NoError(t, r.sc.SetStream("bee", instanceOf(r.sc, "bee"), "chat", 0, "alice"))
	r.write(t,
		`{"type":"assistant","uuid":"a1","message":{"role":"assistant","content":[{"type":"text","text":"first answer"}]}}`,
		`{"type":"assistant","uuid":"a2","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"ls"}}]}}`,
		`{"type":"assistant","uuid":"a3","message":{"role":"assistant","content":[{"type":"thinking","thinking":"private musing"}]}}`,
		`{"type":"assistant","uuid":"a4","message":{"role":"assistant","content":[{"type":"text","text":"second answer"}]}}`,
	)

	require.NoError(t, r.sc.Backtrack(context.Background(), "bee", instanceOf(r.sc, "bee"), "alice", 2, 0))
	got := r.other.texts()
	require.Len(t, got, 1)
	assert.Contains(t, got[0], "first answer")
	assert.Contains(t, got[0], "tool Bash")
	assert.Contains(t, got[0], "second answer")
	assert.NotContains(t, got[0], "private musing", "reasoning is level 3")
	assert.Empty(t, r.local.texts(), "to the channel the stream is bound to, not every channel")

	require.NoError(t, r.sc.Backtrack(context.Background(), "bee", instanceOf(r.sc, "bee"), "alice", 3, 2))
	last := r.other.texts()[1]
	assert.Contains(t, last, "the last 2 entr")
	assert.Contains(t, last, "private musing")
	assert.Contains(t, last, "second answer")
	assert.NotContains(t, last, "first answer", "only the last two")
	assert.Equal(t, core.MessageSystemEvent, r.other.got[1].Kind, "for the operator: no agent can quote or fetch it")
}

func TestBacktrackRefusesWhatItCannotShow(t *testing.T) {
	r := newStreamRig(t)
	ctx := context.Background()
	assert.ErrorIs(t, r.sc.Backtrack(ctx, "bee", instanceOf(r.sc, "bee"), "x", 0, 0), temp.ErrBadRequest, "a backtrack names a level")
	assert.ErrorIs(t, r.sc.Backtrack(ctx, "bee", instanceOf(r.sc, "bee"), "x", 2, maxBacktrack+1), temp.ErrBadRequest)
	assert.ErrorIs(t, r.sc.Backtrack(ctx, "bee", instanceOf(r.sc, "bee"), "x", 2, -1), temp.ErrBadRequest)
	assert.ErrorIs(t, r.sc.Backtrack(ctx, "nobody", instanceOf(r.sc, "nobody"), "x", 2, 0), temp.ErrNotFound)

	require.NoError(t, os.Remove(r.transcript))
	assert.ErrorIs(t, r.sc.Backtrack(ctx, "bee", instanceOf(r.sc, "bee"), "x", 2, 0), temp.ErrNotFound, "no transcript to replay")

	require.NoError(t, os.WriteFile(r.transcript, nil, 0o600))
	require.NoError(t, r.sc.Backtrack(ctx, "bee", instanceOf(r.sc, "bee"), "x", 2, 0))
	assert.True(t, strings.Contains(strings.Join(r.local.texts(), ""), "nothing to show"), "an empty past is said so")
}

func TestLettingABindingGoDropsItsView(t *testing.T) {
	r := newStreamRig(t)
	require.NoError(t, r.sc.SetStream("bee", instanceOf(r.sc, "bee"), "chat", 3, "alice"))
	require.NoError(t, r.sc.Pause("bee", instanceOf(r.sc, "bee"), "alice"))
	bindings{r.layer, r.sc.views, r.sc.saved}.Unbind("bee")
	level, viewer := r.sc.views.info("bee")
	assert.Zero(t, level)
	assert.Empty(t, viewer)
	r.say(t, "a name spawned again is not paused")
	assert.Len(t, r.local.texts(), 1)
}

func TestTheOperatorsStreamIsTheOperatorsViewAndAViewerMismatchIsAConflict(t *testing.T) {
	r := newStreamRig(t)
	api := newStreamAPI(nil, r.sc, nil, reach.Owners{Channels: []config.Channel{{Name: "chat", Owner: "alice"}}, Node: "alice"})
	require.NoError(t, api.SetStream(context.Background(), reach.Admin, "bee", "chat", 2))
	_, viewer := r.sc.views.info("bee")
	assert.Equal(t, operatorViewer, viewer, "the view is the operator's, so no one else's control takes")

	err := translate(r.sc.Pause("bee", instanceOf(r.sc, "bee"), "someone-else"))
	require.Error(t, err)
	assert.ErrorIs(t, err, apitypes.ErrConflict)
}

func TestAResumeThatFailsKeepsWhatItDidNotSendAndStaysPaused(t *testing.T) {
	r := newStreamRig(t)
	require.NoError(t, r.sc.SetStream("bee", instanceOf(r.sc, "bee"), "chat", 0, "alice"))
	require.NoError(t, r.sc.Pause("bee", instanceOf(r.sc, "bee"), "alice"))
	for _, m := range []string{"one", "two", "three"} {
		r.say(t, m)
	}

	var sent []string
	r.sc.send = func(ctx context.Context, agent string, m core.Message) error {
		if m.Text == "two" {
			r.say(t, "four") // arrives while the batch is going out
			return fmt.Errorf("the channel is down")
		}
		sent = append(sent, m.Text)
		return nil
	}
	err := r.sc.Resume(context.Background(), "bee", instanceOf(r.sc, "bee"), "alice")
	require.Error(t, err)
	assert.Equal(t, []string{"one"}, sent)

	r.sc.send = func(ctx context.Context, agent string, m core.Message) error {
		sent = append(sent, m.Text)
		return nil
	}
	require.NoError(t, r.sc.Resume(context.Background(), "bee", instanceOf(r.sc, "bee"), "alice"), "still paused, so a retry works")
	assert.Equal(t, []string{"one", "two", "three", "four"}, sent, "nothing lost, in the agent's order")
}

func TestACompactionRecordIsShownInTheAgentsOutputMarkedAsPaos(t *testing.T) {
	r := newStreamRig(t)
	require.NoError(t, r.sc.SetStream("bee", instanceOf(r.sc, "bee"), "chat", core.LevelLog, "alice"))
	rec := compact.Record{Agent: "bee", Started: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), Trigger: compact.Due, Before: 90, After: 20, Done: true}
	compactLog(context.Background(), r.layer, r.sc.views, func() int { return 1 })(rec)
	r.other.mu.Lock()
	got := append([]core.Message(nil), r.other.got...)
	r.other.mu.Unlock()
	require.Len(t, got, 1, "the record goes where the agent's output goes")
	assert.Equal(t, "bee", got[0].Sender, "it is still the agent's output, so it routes as the agent's")
	assert.Equal(t, "(pao): "+rec.String(), got[0].Text, "but its words are pao's, and marked so once")
	assert.Equal(t, 1, strings.Count(got[0].Shown(), "(pao)"), "shown with the agent's name, still marked once")
}

func TestBindingChangesWaitForDelivery(t *testing.T) {
	for _, change := range []string{"Bind", "SetStream"} {
		t.Run(change, func(t *testing.T) {
			r := newStreamRig(t)
			require.NoError(t, r.sc.SetStream("bee", instanceOf(r.sc, "bee"), "chat", 1, "alice"))
			old := r.sc.views.m["bee"]
			done := make(chan error, 1)
			err := r.sc.views.deliver("bee", old, func() error {
				go func() {
					if change == "Bind" {
						done <- (bindings{r.layer, r.sc.views, r.sc.saved}).Bind("bee", "local")
					} else {
						done <- r.sc.SetStream("bee", instanceOf(r.sc, "bee"), "local", 1, "bob")
					}
				}()
				waitForBindingChange(t, old)
				return r.sc.send(t.Context(), "bee", core.Message{Sender: "bee", Text: "original"})
			})
			require.NoError(t, err)
			require.NoError(t, <-done)
			assert.Equal(t, []string{"original"}, r.other.texts())
			assert.Empty(t, r.local.texts())
			assert.ErrorIs(t, r.sc.views.deliver("bee", old, func() error { return nil }), errViewer)
		})
	}
}

func TestQueuedSetStreamCannotReplaceANewerView(t *testing.T) {
	r := newStreamRig(t)
	require.NoError(t, r.sc.SetStream("bee", instanceOf(r.sc, "bee"), "chat", 1, "alice"))
	old := r.sc.views.m["bee"]
	// Hold delivery open while a request picks up the old view.
	old.delivery.RLock()
	done := make(chan error, 1)
	go func() { done <- r.sc.SetStream("bee", instanceOf(r.sc, "bee"), "local", 1, "bob") }()
	// Simulate a competing binding change winning the race.
	waitForBindingChange(t, old)
	r.sc.apply("bee", savedStream{Channel: "chat", Level: 2, Viewer: "carol"})
	old.delivery.RUnlock()
	require.ErrorIs(t, <-done, errViewer)
	_, viewer := r.sc.views.info("bee")
	assert.Equal(t, "carol", viewer)
}

func TestResumeKeepsItsBindingUntilDeliveryFinishes(t *testing.T) {
	r := newStreamRig(t)
	const name = "worker"
	require.NoError(t, r.reg.AddTemp(core.Profile{Name: name, Backend: "codex"}, registry.TempInfo{}))
	require.NoError(t, r.sc.SetStream(name, instanceOf(r.sc, name), "chat", 1, "alice"))
	require.NoError(t, r.sc.Pause(name, instanceOf(r.sc, name), "alice"))
	require.True(t, r.sc.views.hold(name, core.Message{Sender: name, Text: "old task"}))
	require.True(t, r.sc.views.hold(name, core.Message{Sender: name, Text: "old tail"}))
	old := r.sc.views.m[name]
	started, release := make(chan struct{}), make(chan struct{})
	send := r.sc.send
	r.sc.send = func(ctx context.Context, agent string, m core.Message) error {
		if m.Text == "old task" {
			close(started)
			<-release
		}
		return send(ctx, agent, m)
	}
	done := make(chan error, 1)
	go func() { done <- r.sc.Resume(t.Context(), name, instanceOf(r.sc, name), "alice") }()
	<-started
	// A stalled channel must not hold up an unrelated agent.
	require.NoError(t, r.sc.SetStream("bee", instanceOf(r.sc, "bee"), "local", 1, "bob"))
	rebound := make(chan error, 1)
	go func() {
		bindings{r.layer, r.sc.views, r.sc.saved}.Unbind(name)
		if err := r.reg.Remove(name); err != nil {
			rebound <- err
			return
		}
		if err := r.reg.AddTemp(core.Profile{Name: name, Backend: "claude-code"}, registry.TempInfo{}); err != nil {
			rebound <- err
			return
		}
		rebound <- r.sc.SetStream(name, instanceOf(r.sc, name), "local", 1, "bob")
	}()
	waitForBindingChange(t, old)
	close(release)
	require.ErrorIs(t, <-done, errViewer)
	require.NoError(t, <-rebound)
	require.NoError(t, send(t.Context(), name, core.Message{Sender: name, Text: "new task"}))
	assert.Equal(t, []string{"old task"}, r.other.texts())
	assert.Equal(t, []string{"new task"}, r.local.texts())
}

type delayedReplay struct {
	core.TranscriptReader
	started, release chan struct{}
}

func (d delayedReplay) Parse(line []byte) ([]core.Entry, error) {
	close(d.started)
	<-d.release
	return d.TranscriptReader.Parse(line)
}

func TestBacktrackDoesNotSendOldHistoryToNewBinding(t *testing.T) {
	r := newStreamRig(t)
	const name = "worker"
	p := core.Profile{Name: name, Backend: "claude-code", Transcript: core.Transcript{Format: "claude-code", Path: r.transcript}}
	require.NoError(t, r.reg.AddTemp(p, registry.TempInfo{}))
	r.write(t, `{"type":"assistant","uuid":"a1","message":{"role":"assistant","content":[{"type":"text","text":"old task"}]}}`)
	rd := delayedReplay{compiledBackends().formats[p.Transcript.Format], make(chan struct{}), make(chan struct{})}
	r.sc.formats = transcriptReaders{p.Transcript.Format: rd}
	b := bindings{r.layer, r.sc.views, r.sc.saved}
	require.NoError(t, b.Bind(name, "chat"))
	// The registry entry remains visible briefly after teardown unbinds it.
	b.Unbind(name)
	done := make(chan error, 1)
	go func() { done <- r.sc.Backtrack(t.Context(), name, instanceOf(r.sc, name), "alice", 1, 1) }()
	<-rd.started
	require.NoError(t, r.reg.Remove(name))
	require.NoError(t, r.reg.AddTemp(core.Profile{Name: name, Backend: "codex"}, registry.TempInfo{}))
	require.NoError(t, b.Bind(name, "local"))
	close(rd.release)
	require.ErrorIs(t, <-done, errViewer)
	require.Empty(t, r.local.texts())
	require.Empty(t, r.other.texts())
}

// A pending writer prevents another read of this binding.
func waitForBindingChange(t *testing.T, old *view) {
	t.Helper()
	assert.Eventually(t, func() bool {
		if !old.delivery.TryRLock() {
			return true
		}
		old.delivery.RUnlock()
		return false
	}, time.Second, time.Millisecond)
}

func TestTaskOutputStreamRedirect(t *testing.T) {
	r := newStreamRig(t)
	o := reach.Owners{Node: "owner", Channels: []config.Channel{{Name: "chat", Owner: "owner"}}}
	r.sc.owners = &o
	require.Error(t, r.sc.taskOutput("other", "chat"))
	require.Error(t, r.sc.taskOutput("owner", "missing"))
	require.NoError(t, r.sc.taskOutput("owner", "chat"))
	require.NoError(t, r.reg.AddTemp(core.Profile{Name: "worker", User: "owner"}, registry.TempInfo{OneOff: true, Channel: "local"}))
	api := newStreamAPI(access.OperatorOnly{}, r.sc, nil, o)
	require.NoError(t, r.layer.Bind("worker", "local"))
	send := func(text string) {
		_, err := r.layer.Send(t.Context(), "worker", core.Message{Sender: "worker", Kind: core.MessageContent, Text: text})
		require.NoError(t, err)
	}
	send("first")
	require.NoError(t, api.SetStream(t.Context(), reach.Admin, "worker", "chat", 1))
	send("second")
	require.NoError(t, r.layer.Bind("worker", "local"))
	r.sc.restore()
	send("third")
	require.Equal(t, []string{"first"}, r.local.texts())
	require.Equal(t, []string{"second", "third"}, r.other.texts())
	require.NoError(t, r.layer.Bind("worker", "local"))
	o.Channels[0].Owner = "other"
	r.sc.restore()
	require.Empty(t, r.sc.saved.all())
	require.Error(t, api.SetStream(t.Context(), reach.Admin, "worker", "chat", 1))
	o.Channels[0].Owner = "owner"
	send("fourth")
	require.Equal(t, []string{"first", "fourth"}, r.local.texts())
}

const operatorViewer = "operator"

func TestStreamKeepsTheCallerAsViewer(t *testing.T) {
	r := newStreamRig(t)
	api := newStreamAPI(allowOnly(access.Watch), r.sc, nil, reach.Owners{Channels: []config.Channel{{Name: "chat", Owner: "alice"}}})
	owner := reach.Person("alice")
	ctx := t.Context()
	require.NoError(t, api.SetStream(ctx, owner, "bee", "chat", 2))
	_, viewer := r.sc.views.info("bee")
	require.Equal(t, owner.Subject().String(), viewer)
	require.ErrorIs(t, api.View(ctx, reach.Person("other"), "bee", "pause", 0, 0), apitypes.ErrNotFound)
	require.NoError(t, api.View(ctx, owner, "bee", "pause", 0, 0))
	require.NoError(t, api.View(ctx, reach.Admin, "bee", "resume", 0, 0))
}
