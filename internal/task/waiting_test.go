package task

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

func waitWarnings(t *testing.T, s *Service) *[]string {
	t.Helper()
	var bodies []string
	s.Notify = func(_ context.Context, owner string, n core.Notice, body string) {
		if n.Kind == core.NoticeTaskWaiting {
			require.Equal(t, access.Operator.String(), owner)
			require.Equal(t, core.NoticeWarn, n.Level)
			bodies = append(bodies, body)
		}
	}
	return &bodies
}

func TestBudgetWaitWarning(t *testing.T) {
	for _, count := range []int{1, 3} {
		o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}}
		d, s := oneOffDispatcher(t, opGrants("r"), &fakeFleet{}, headroomOf{"sub": false}, o)
		d.Warn = func(string) {}
		var jobs []Task
		for range count {
			jobs = append(jobs, create(t, s, access.Operator, "r"))
		}
		bodies := waitWarnings(t, s)
		now := at
		s.Now = func() time.Time { return now }
		d.Pass(t.Context())
		now = now.Add(15 * time.Minute)
		d.Pass(t.Context())
		require.Empty(t, *bodies)
		now = now.Add(time.Minute)
		d.Pass(t.Context())
		require.Len(t, *bodies, 1)
		for _, job := range jobs {
			require.Contains(t, (*bodies)[0], head(job)+" has waited 16m")
		}
		require.Contains(t, (*bodies)[0], "the selected profile has no budget headroom")
		require.Contains(t, (*bodies)[0], "account sub")
		now = now.Add(time.Hour)
		d.Pass(t.Context())
		require.Len(t, *bodies, 1)
		o.profiles = nil
		d.Pass(t.Context())
		require.Len(t, *bodies, 1)
		now = now.Add(time.Hour)
		d.Pass(t.Context())
		require.Len(t, *bodies, 2)
	}
}

func TestFolderWaitWarning(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Name: "bee", Profile: "writer", Tags: []string{"r"}, Running: true, Account: "sub"}}}
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}, spawnErr: &core.MountHeld{Folder: "/data", Holder: "bee"}}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	holder := create(t, s, access.Operator, "r")
	d.Pass(t.Context())
	require.Equal(t, "bee", get(t, s, holder.ID).Assignee)
	_, err := s.Report(t.Context(), access.Agent("bee"), holder.ID, Report{Status: Running})
	require.NoError(t, err)
	job := create(t, s, access.Operator, "r")
	bodies := waitWarnings(t, s)
	now := at
	s.Now = func() time.Time { return now }
	pass := func() { d.Pass(t.Context()); d.Wait() }
	pass()
	now = now.Add(time.Hour)
	pass()
	require.Empty(t, *bodies)
	o.spawnErr = &core.MountHeld{Folder: "/data", Holder: "missing"}
	pass()
	now = now.Add(time.Hour)
	pass()
	require.Len(t, *bodies, 1)
	require.Contains(t, (*bodies)[0], job.ID)
	require.Contains(t, (*bodies)[0], "missing")
}

func TestBudgetWaitGroupsSeparateAccounts(t *testing.T) {
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}, {Name: "reader", Account: "other"}}}
	d, s := oneOffDispatcher(t, opGrants("r"), &fakeFleet{}, headroomOf{"sub": false, "other": false}, o)
	d.Warn = func(string) {}
	create(t, s, access.Operator, "r")
	job := newTask("r")
	job.Profile = "reader"
	_, err := s.Create(t.Context(), access.Operator, job)
	require.NoError(t, err)
	bodies := waitWarnings(t, s)
	now := at
	s.Now = func() time.Time { return now }
	d.Pass(t.Context())
	now = now.Add(time.Hour)
	d.Pass(t.Context())
	require.Len(t, *bodies, 2)
}

func TestBudgetWaitWarningWithBusyAgent(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Name: "bee", Profile: "writer", Tags: []string{"r"}, Running: true, Account: "sub"}}}
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}}
	h := headroomOf{"sub": true}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, h, o)
	d.Warn = func(string) {}
	holder := create(t, s, access.Operator, "r")
	d.Pass(t.Context())
	_, err := s.Report(t.Context(), access.Agent("bee"), holder.ID, Report{Status: Running})
	require.NoError(t, err)

	h["sub"] = false
	job := create(t, s, access.Operator, "r")
	bodies := waitWarnings(t, s)
	now := at
	s.Now = func() time.Time { return now }
	d.Pass(t.Context())
	now = now.Add(time.Hour)
	d.Pass(t.Context())
	require.Len(t, *bodies, 1)
	require.Contains(t, (*bodies)[0], job.ID)
	require.Contains(t, (*bodies)[0], "no budget headroom (account sub)")
}

func TestLiveTriggerTurnDoesNotWarn(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{
		{Name: "bee", Tags: []string{"r"}, Account: "sub", Running: true},
		{Name: "ant", Tags: []string{"r"}, Account: "sub", Running: true},
	}}
	d, s := dispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true})
	first := fired(t, s, "review", 0)
	second := fired(t, s, "review", 1)
	bodies := waitWarnings(t, s)
	d.Pass(t.Context())
	require.Equal(t, Assigned, get(t, s, first.ID).Status)
	s.Now = func() time.Time { return at.Add(20 * time.Minute) }
	d.Pass(t.Context())
	require.Equal(t, waitingText(first), last(get(t, s, second.ID)).Text)
	require.Empty(t, *bodies)
}
