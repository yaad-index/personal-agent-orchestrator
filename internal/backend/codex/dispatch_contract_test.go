//go:build linux && contract && spike

package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/agenttoken"
	"github.com/yaad-index/personal-agent-orchestrator/internal/control"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/harvest"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mirror"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/tmux"
	"github.com/yaad-index/personal-agent-orchestrator/internal/trigger"
	"github.com/yaad-index/personal-agent-orchestrator/internal/workdir"
)

// ScheduledBudget wires the node's budget book from outside the adapter.
// Reset requests a native exhausted-window report from the previous worker.
type ScheduledBudget struct {
	Reset      time.Time
	WeeklyOnly bool
	Restore    func(core.BudgetFigure, time.Time) task.Headroom
	Advance    func()
}

// RunNativeScheduled connects the serial worker trial to the node's MCP
// implementation without importing the backend registry from this package.
func RunNativeScheduled(t *testing.T, cancel bool, allowance ScheduledBudget, serve func(*task.Service, *agenttoken.Registry, func(string) bool) http.Handler) {
	t.Helper()
	w := scheduleWorker(t, allowance)
	w.tokens = agenttoken.New()
	w.token = w.tokens.Mint("worker")
	w.handler = serve(w.dispatcher.Svc, w.tokens, func(name string) bool { return name == "worker" && w.active.Load() })
	trial := scheduledWrite
	if cancel {
		trial = canceledWrite
	}
	runWorkerTrial(t, trial, w)
}

// The fixture supplies the isolated worker at the OneOffs boundary while
// production subscription recipes remain disabled. The dispatcher owns
// assignment, delivery and removal. Only the fixture account has headroom.
type scheduledWorker struct {
	allowance        ScheduledBudget
	tokens           *agenttoken.Registry
	token            string
	handler          http.Handler
	active           atomic.Bool
	reported         atomic.Bool
	dispatcher       *task.Dispatcher
	job              task.Task
	requested, ready chan struct{}
	profile          core.Profile
	driver           *tmux.Driver
	server           *remoteSession
	harvests         *harvest.Store
	deliveries       int
}

func (w *scheduledWorker) Candidates() []task.Candidate { return nil }
func (w *scheduledWorker) Recipes() []task.Recipe {
	return []task.Recipe{{Name: "builder", Tags: []string{"code"}, Account: "fixture"}}
}
func (w *scheduledWorker) Forget(string, string) error { return errors.New("unexpected secret") }

func (w *scheduledWorker) Spawn(ctx context.Context, owner access.Subject, recipe, secret, checkout string, tags []string) (core.Profile, error) {
	if owner != access.Operator || recipe != "builder" || secret != "" || checkout != "" || !slices.Equal(tags, []string{"code"}) {
		return core.Profile{}, errors.New("unexpected worker request")
	}
	close(w.requested)
	select {
	case <-w.ready:
		return w.profile, nil
	case <-ctx.Done():
		return core.Profile{}, ctx.Err()
	}
}

func (w *scheduledWorker) Deliver(ctx context.Context, agent, owner, text string) error {
	w.deliveries++
	run, ok := w.dispatcher.Svc.RunOf(agent)
	if !ok || run.ID != w.job.ID || agent != w.profile.Name || owner != access.Operator.String() || text != task.Brief(w.job) {
		return errors.New("unexpected task handoff")
	}
	return control.New(w.driver).Deliver(ctx, w.profile, core.Message{Text: text})
}

func (w *scheduledWorker) Kill(ctx context.Context, owner access.Subject, agent string) (string, bool, error) {
	if owner != access.Operator || agent != w.profile.Name {
		return "", false, errors.New("wrong worker")
	}
	if err := control.New(w.driver).Kill(ctx, w.profile); err != nil {
		return "", false, err
	}
	w.active.Store(false)
	w.tokens.Revoke(agent)
	w.server.stop()
	m, err := w.harvests.Harvest(ctx, agent, "builder", harvest.Origin{Fresh: true}, w.profile.Tags, w.profile.Workdir, owner)
	if err != nil {
		return "", false, err
	}
	if !m.Complete {
		return "", false, errors.New("incomplete worker harvest")
	}
	dirs := workdir.Provisioner{Root: filepath.Dir(w.profile.Workdir)}
	return m.ID, false, dirs.Remove(filepath.Base(w.profile.Workdir))
}

func scheduleWorker(t *testing.T, allowance ScheduledBudget) *scheduledWorker {
	t.Helper()
	ctx := t.Context()
	policy, err := gate.LoadPolicy(filepath.Join(t.TempDir(), "policy"), gate.Rule{Tool: task.ActionReport, Effect: gate.EffectAllow})
	require.NoError(t, err)
	svc := &task.Service{Store: &task.Store{Root: t.TempDir()}, Auth: access.OperatorOnly{}, Gate: &gate.Gate{Policy: policy}}
	now := time.Now().UTC()
	e := trigger.Engine{Store: &trigger.Store{Dir: t.TempDir()}, Tasks: svc, Now: func() time.Time { return now }}
	_, _, err = e.Set(access.Operator, trigger.Trigger{Name: "build", Signal: trigger.Signal{Kind: trigger.SignalTime, Every: "1h"},
		Task: trigger.Spec{Title: "Build the implementation", Description: "Copy source to result.py and run make test.", Done: "The implementation passes the tests.", Tags: []string{"code"}}})
	require.NoError(t, err)
	e.Pass(ctx)
	jobs, err := svc.Store.List()
	require.NoError(t, err)
	require.Empty(t, jobs)
	now = now.Add(time.Hour)
	e.Pass(ctx)
	e.Pass(ctx)
	jobs, err = svc.Store.List()
	require.NoError(t, err)
	require.Len(t, jobs, 1)
	w := &scheduledWorker{allowance: allowance, requested: make(chan struct{}), ready: make(chan struct{}), job: jobs[0].Task, harvests: harvest.New(t.TempDir(), nil)}
	require.Equal(t, "build", w.job.Trigger)
	require.Equal(t, access.Operator.String(), w.job.Owner)
	require.False(t, w.job.Unaccepted)
	d := task.NewDispatcher(svc, w, nil)
	w.dispatcher = d
	d.OneOffs = w
	return w
}

// Follow the live rollout from before the first turn. Replaying a retired
// worker would incorrectly treat history as a new allowance observation.
func (w *scheduledWorker) observe(t *testing.T, root string) func() {
	t.Helper()
	if w.allowance.Reset.IsZero() {
		return func() { w.dispatcher.Budget = w.allowance.Restore(core.BudgetFigure{}, time.Time{}) }
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	t.Cleanup(func() { cancel(); <-done })
	var figure core.BudgetFigure
	var observed time.Time
	rd := Reader{weeklyOnly: w.allowance.WeeklyOnly, report: func(f core.BudgetFigure, at time.Time) {
		figure, observed = f, at
		cancel()
	}}
	follower := mirror.Mirror{Reader: rd, Poll: 20 * time.Millisecond}
	go func() {
		defer close(done)
		if err := follower.Follow(ctx, root, mirror.FromStart, func(core.Entry) {}); err != nil {
			t.Error(err)
		}
	}()
	return func() {
		select {
		case <-done:
			require.False(t, observed.IsZero())
			w.dispatcher.Budget = w.allowance.Restore(figure, observed)
		case <-time.After(3 * time.Second):
			t.Fatal("missing native budget report")
		}
	}
}

func (w *scheduledWorker) request(t *testing.T, cancel bool) {
	t.Helper()
	ctx := t.Context()
	d := w.dispatcher
	// One second before the retry or reset the task must still wait.
	d.Pass(ctx)
	held, _, err := d.Svc.Store.Get(w.job.ID)
	require.NoError(t, err)
	require.NotEmpty(t, held.Log)
	require.Contains(t, held.Log[len(held.Log)-1].Text, "no budget headroom")
	require.Empty(t, held.Assignee)
	w.allowance.Advance()
	d.Pass(ctx)
	select {
	case <-w.requested:
	case <-time.After(3 * time.Second):
		t.Fatal("no one-off requested")
	}
	d.Pass(ctx)
	if cancel {
		_, err := d.Svc.Cancel(ctx, access.Operator, w.job.ID, "withdraw before delivery")
		require.NoError(t, err)
	}
}

func (w *scheduledWorker) handoff(t *testing.T, tm fixtureTmux, s *remoteSession, home string, cancel bool) string {
	t.Helper()
	w.profile = core.Profile{Name: "worker", Backend: Name, Account: "fixture", Tags: []string{"code"}, Workdir: filepath.Join(filepath.Dir(home), "work"), Transcript: core.Transcript{Format: Name, Path: filepath.Dir(home)}}
	w.server = s
	socket, err := tm("display-message", "-p", "#{socket_path}").Output()
	require.NoError(t, err)
	require.NoError(t, tm("rename-session", tmux.SessionName(w.profile.Name)).Run())
	w.driver = tmux.New(tmux.WithSocket(filepath.Base(strings.TrimSpace(string(socket)))))
	close(w.ready)
	w.dispatcher.Wait()
	if cancel {
		require.Zero(t, w.deliveries)
		return ""
	}
	require.Equal(t, 1, w.deliveries)
	got, _, err := w.dispatcher.Svc.Store.Get(w.job.ID)
	require.NoError(t, err)

	require.Equal(t, w.profile.Name, got.Assignee)
	return task.Brief(w.job)
}

func (w *scheduledWorker) finish(t *testing.T, cancel bool, markers ...string) {
	t.Helper()
	ctx := t.Context()
	d := w.dispatcher
	if !cancel {
		got, _, err := d.Svc.Store.Get(w.job.ID)
		require.NoError(t, err)
		require.Equal(t, task.Done, got.Status, "Codex must report completion through MCP")
		require.True(t, w.reported.Load())
	}
	for range 2 {
		d.Pass(ctx)
		d.Wait()
	}
	got, folder, err := d.Svc.Store.Get(w.job.ID)
	require.NoError(t, err)
	require.Equal(t, task.FolderArchive, folder)
	_, ok := d.Svc.RunOf(w.profile.Name)
	require.False(t, ok)
	up, err := w.driver.HasSession(ctx, w.profile.Name)
	require.NoError(t, err)
	require.False(t, up)
	_, live := w.tokens.Resolve(w.token)
	require.False(t, live)
	require.NoDirExists(t, w.profile.Workdir)
	list, err := w.harvests.List(access.Operator)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, w.profile.Name, list[0].Agent)

	// Check retained output even when cancellation prevented a turn.
	markers = append(markers, w.token)
	for _, record := range []any{got, list[0]} {
		raw, err := json.Marshal(record)
		require.NoError(t, err)
		requireNoFixtureToken(t, string(raw), markers...)
	}
	for _, file := range list[0].Files {
		data, err := w.harvests.Read(access.Operator, list[0].ID, file.Path)
		require.NoError(t, err)
		requireNoFixtureToken(t, string(data), markers...)
	}

	if cancel {
		require.Equal(t, task.Canceled, got.Status)
		require.Empty(t, got.Assignee)
		_, err = w.harvests.Read(access.Operator, list[0].ID, "result.py")
		require.ErrorIs(t, err, harvest.ErrNotFound)
		return
	}
	require.Equal(t, task.Done, got.Status)
	require.True(t, got.Removed)
	require.Contains(t, got.Log[len(got.Log)-1].Text, list[0].ID)
	data, err := w.harvests.Read(access.Operator, list[0].ID, "result.py")
	require.NoError(t, err)
	require.Equal(t, workerSource, string(data))
}

func (w *scheduledWorker) reportCall(out http.ResponseWriter) {
	out.Header().Set("Content-Type", "text/event-stream")
	_, _ = fmt.Fprintf(out, `event: response.created
data: {"type":"response.created","response":{"id":"resp_report"}}

event: response.output_item.done
data: {"type":"response.output_item.done","item":{"type":"function_call","namespace":"mcp__pao","name":"report_task","call_id":"call_report","arguments":"{\"id\":\"%s\",\"status\":\"done\"}"}}

event: response.completed
data: {"type":"response.completed","response":{"id":"resp_report","object":"response","status":"completed"}}

`, w.job.ID)
}

func workerRequest(r *http.Request) ([]byte, error) {
	var data []byte
	var err error
	if r.Header.Get("Content-Encoding") == "zstd" {
		cmd := exec.Command("zstd", "-dc")
		cmd.Stdin = r.Body
		data, err = cmd.Output()
	} else {
		data, err = io.ReadAll(r.Body)
	}
	return data, err
}

func (w *scheduledWorker) respond(t *testing.T, out http.ResponseWriter, r *http.Request, trial renewalTrial, issued *atomic.Bool) {
	data, err := workerRequest(r)
	if err != nil {
		t.Error(err)
		http.Error(out, "invalid request", http.StatusBadRequest)
		return
	}
	body := string(data)
	switch {
	case !strings.Contains(body, w.job.ID) || !strings.Contains(body, "mcp__pao"):
		writeFixtureReply(out, "background")
	case strings.Contains(body, "call_report"):
		writeFixtureReply(out, "writer-renewed-answer")
	case strings.Contains(body, "call_search"):
		if !strings.Contains(body, "report_task") {
			t.Error("missing report_task discovery")
		}
		w.reported.Store(true)
		w.reportCall(out)
	case strings.Contains(body, "call_test"):
		if !strings.Contains(body, "workspace-written") {
			t.Error("workspace test failed")
		}
		out.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(out, `event: response.created
data: {"type":"response.created","response":{"id":"resp_search"}}

event: response.output_item.done
data: {"type":"response.output_item.done","item":{"type":"tool_search_call","call_id":"call_search","execution":"client","arguments":{"query":"report_task"}}}

event: response.completed
data: {"type":"response.completed","response":{"id":"resp_search","object":"response","status":"completed"}}

`)
	case issued.CompareAndSwap(false, true):
		writeWorkspaceProbe(out, trial)
	default:
		writeFixtureReply(out, "background")
	}
}
