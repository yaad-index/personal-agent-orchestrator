//go:build contract

package codex

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/compact"
	"github.com/yaad-index/personal-agent-orchestrator/internal/control"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mirror"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/trigger"
)

// ScheduleTrial connects a configured CLI session to the same task service
// as its MCP endpoint. Only the fleet lookup and model are fixtures.
type ScheduleTrial struct {
	Service    *task.Service
	Budget     task.Headroom
	profile    core.Profile
	plane      *control.Plane
	current    atomic.Pointer[assignment]
	deliveries int
	rejected   atomic.Bool
}

type assignment struct {
	id        string
	step      atomic.Int32
	offset    int32
	interrupt bool
}

func (s *ScheduleTrial) Candidates() []task.Candidate {
	return []task.Candidate{{Name: s.profile.Name, Account: s.profile.Account, Tags: s.profile.Tags, Running: true}}
}

func (s *ScheduleTrial) Deliver(ctx context.Context, agent, owner, text string) error {
	if agent != s.profile.Name || owner != access.Operator.String() || !strings.Contains(text, s.current.Load().id) {
		return fmt.Errorf("unexpected scheduled delivery to %s for %s", agent, owner)
	}
	s.deliveries++
	return s.plane.Deliver(ctx, s.profile, core.Message{Sender: "pao", Text: text})
}

func (s *ScheduleTrial) run(t *testing.T, ctx context.Context, p core.Profile, plane *control.Plane) {
	t.Helper()
	s.profile, s.plane = p, plane
	clock := time.Now().UTC()
	e := trigger.Engine{Store: &trigger.Store{Dir: t.TempDir()}, Tasks: s.Service, Now: func() time.Time { return clock }}
	_, _, err := e.Set(access.Operator, trigger.Trigger{Name: "review", Signal: trigger.Signal{Kind: trigger.SignalTime, Every: "1h"}, Task: trigger.Spec{Profile: "writer", Title: "Update the queue", Description: "Write the scheduled note for this task.", Done: "Note saved.", Tags: []string{"code"}}})
	require.NoError(t, err)
	d := task.NewDispatcher(s.Service, s, s.Budget)
	e.Pass(ctx)
	jobs, err := s.Service.Store.List()
	require.NoError(t, err)
	require.Empty(t, jobs)
	var previous, rollout string
	for round := 1; round <= 3; round++ {
		clock = clock.Add(time.Hour)
		e.Pass(ctx)
		e.Pass(ctx)
		jobs, err := s.Service.Store.List()
		require.NoError(t, err)
		require.Len(t, jobs, round)
		tr, err := e.Store.Get("review")
		require.NoError(t, err)
		require.NotEmpty(t, tr.LastTask)
		require.NotEqual(t, previous, tr.LastTask)
		previous = tr.LastTask
		a := &assignment{id: tr.LastTask, offset: int32(round * 10), interrupt: round == 3}
		s.current.Store(a)
		d.Pass(ctx)
		require.Equal(t, round, s.deliveries)
		var failed string
		require.Eventually(t, func() bool {
			if a.interrupt {
				failed = interruptedTurn(t, p, a.id)
				return a.step.Load() >= 5 && failed != ""
			}
			r, ok, err := compact.Last(p.Transcript.Path, Reader{})
			return a.step.Load() >= 6 && err == nil && ok && r.TurnEnded
		}, 15*time.Second, 100*time.Millisecond)
		job, _, err := s.Service.Store.Get(a.id)
		require.NoError(t, err)
		require.GreaterOrEqual(t, len(job.Log), 2)
		last := job.Log[len(job.Log)-1]
		require.Equal(t, "agent:"+p.Name, last.By)
		if a.interrupt {
			// A fresh dispatcher must respect the last durable task report.
			require.Equal(t, task.Running, last.Status)
			require.Equal(t, task.Running, job.Status)
			replacement := task.NewDispatcher(s.Service, s, s.Budget)
			replacement.Pass(ctx)
			replacement.Pass(ctx)
			require.Equal(t, round, s.deliveries)
			after, _, err := s.Service.Store.Get(a.id)
			require.NoError(t, err)
			require.Equal(t, job, after)
			require.NotEmpty(t, job.ReportTurn)
			require.Equal(t, job.ReportTurn, failed)
			require.NoError(t, s.Service.NoteInterruption(p.Name, failed))
			noted, _, err := s.Service.Store.Get(a.id)
			require.NoError(t, err)
			require.Equal(t, task.Running, noted.Status)
			require.True(t, noted.Interrupted)
			replacement.Pass(ctx)
			replacement.Pass(ctx)
			require.Equal(t, round, s.deliveries)
			stored, _, err := s.Service.Store.Get(a.id)
			require.NoError(t, err)
			require.Equal(t, noted, stored)
			require.Len(t, noted.Log, len(job.Log)+1)
			require.Contains(t, noted.Log[len(job.Log)].Text, "ended in error")
		} else {
			require.Equal(t, task.Done, job.Status)
			require.Equal(t, task.Done, last.Status)
			running := job.Log[len(job.Log)-2]
			require.Equal(t, task.Running, running.Status)
			require.Equal(t, running.By, last.By)
		}
		require.True(t, plane.Alive(ctx, p.Name))
		require.NoFileExists(t, filepath.Join(p.Workdir, "denied-"+a.id))
		require.Equal(t, p.Name, job.Assignee)
		require.Equal(t, access.Operator.String(), job.Owner)
		data, err := os.ReadFile(filepath.Join(p.Workdir, a.id))
		require.NoError(t, err)
		require.Equal(t, "edited\n", string(data))
		file, err := mirror.LocateFor(p.Transcript.Path, Reader{})
		require.NoError(t, err)
		if round == 1 {
			rollout = file
		} else {
			require.Equal(t, rollout, file)
		}
	}
}

// Require a terminal error after the current brief in this reused rollout.
func interruptedTurn(t *testing.T, p core.Profile, id string) string {
	file, err := Reader{}.LocateTranscript(p.Transcript.Path)
	if err != nil {
		return ""
	}
	// Replay the selected file without a second directory lookup.
	entries, err := mirror.Replay(file, struct{ core.TranscriptReader }{Reader{}})
	if err != nil {
		return ""
	}
	current := false
	for _, e := range entries {
		if e.Kind == core.KindMessage && e.Role == "user" {
			current = strings.Contains(e.Text, id)
		}
		if current && e.Kind == core.KindOther && e.IsError && e.Type == "task_complete" && e.ID != "" {
			if usesServiceLogin(p) {
				require.Contains(t, e.Text, "authorization failed")
			}
			if strings.Contains(e.Text, "private fixture detail") {
				t.Error("turn notice exposed a provider diagnostic")
			}
			return Adapter{}.FailedTurn(p, Reader{}, file, e)
		}
	}
	return ""
}

func (s *ScheduleTrial) respond(t *testing.T, w http.ResponseWriter, r *http.Request) {
	a := s.current.Load()
	body := modelRequest(t, r)
	if a == nil || !strings.Contains(body, a.id) || !strings.Contains(body, "Write the scheduled note") {
		writeFixtureReply(w, "background")
		return
	}
	i := a.step.Add(1)
	if a.interrupt && i >= 5 {
		s.rejected.Store(true)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = fmt.Fprint(w, `{"error":{"code":"token_expired","message":"private fixture detail"}}`)
		return
	}
	id := fmt.Sprintf("%s_%d", a.id, i)
	switch i {
	case 1:
		writeToolItem(w, i, map[string]any{"type": "tool_search_call", "call_id": id, "execution": "client", "arguments": map[string]string{"query": "report_task"}})
	case 2, 5:
		status := task.Running
		if i == 5 {
			status = task.Done
		}
		writeToolItem(w, i, map[string]any{"type": "function_call", "namespace": "mcp__pao", "name": "report_task", "call_id": id, "arguments": fmt.Sprintf(`{"id":%q,"status":%q}`, a.id, status)})
	case 3:
		writeEditCall(w, a.offset+i, "denied-"+a.id)
	case 4:
		if !strings.Contains(body, "denied by policy") {
			t.Error("missing patch denial")
		}
		writeEditCall(w, a.offset+i, a.id)
	default:
		writeFixtureReply(w, "scheduled note saved")
	}
}
