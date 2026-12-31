package task

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
)

// fired makes a task as a firing of trigger does, made at the given second
// after at, so the order made is plain.
func fired(t *testing.T, s *Service, trigger string, second int) Task {
	t.Helper()
	s.Now = func() time.Time { return at.Add(time.Duration(second) * time.Second) }
	n := newTask("r")
	n.Trigger = trigger
	tk, err := s.Create(context.Background(), access.Operator, n)
	require.NoError(t, err)
	return tk
}

func waitingText(first Task) string {
	return "waiting: task " + first.ID + " of trigger " + first.Trigger + " is not over, and a trigger's tasks run one at a time"
}

func finish(t *testing.T, s *Service, tk Task) {
	t.Helper()
	got := get(t, s, tk.ID)
	_, err := s.Report(context.Background(), access.Agent(got.Assignee), tk.ID, Report{Status: Done})
	require.NoError(t, err)
}

func TestATriggersTasksRunOneAtATimeInTheOrderMade(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{
		{Profile: "writer", Name: "bee", Tags: []string{"r"}, Account: "sub", Running: true},
		{Profile: "writer", Name: "wasp", Tags: []string{"r"}, Account: "sub", Running: true},
		{Profile: "writer", Name: "ant", Tags: []string{"r"}, Account: "sub", Running: true},
	}}
	d, s := dispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true})
	first := fired(t, s, "review", 0)
	second := fired(t, s, "review", 1)
	third := fired(t, s, "review", 2)
	other := fired(t, s, "", 3)
	d.Pass(context.Background())

	assert.Equal(t, Assigned, get(t, s, first.ID).Status, "the first made runs")
	for _, w := range []Task{second, third} {
		got := get(t, s, w.ID)
		assert.Equal(t, Open, got.Status, "the rest wait, though agents are free")
		assert.Empty(t, got.Assignee)
		assert.Equal(t, waitingText(first), last(got).Text, "and say why")
	}
	assert.Equal(t, Assigned, get(t, s, other.ID).Status, "a task of no trigger is not held back by one")

	d.Pass(context.Background())
	assert.Equal(t, Open, get(t, s, second.ID).Status, "still waiting while the first is not over")

	finish(t, s, first)
	d.Pass(context.Background())
	assert.Equal(t, Assigned, get(t, s, second.ID).Status, "the next goes once the first is over")
	got := get(t, s, third.ID)
	assert.Equal(t, Open, got.Status)
	assert.Equal(t, waitingText(second), last(got).Text)

	finish(t, s, second)
	d.Pass(context.Background())
	assert.Equal(t, Assigned, get(t, s, third.ID).Status)
}

func TestTwoTriggersQueueApart(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{
		{Profile: "writer", Name: "bee", Tags: []string{"r"}, Account: "sub", Running: true},
		{Profile: "writer", Name: "wasp", Tags: []string{"r"}, Account: "sub", Running: true},
	}}
	d, s := dispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true})
	a := fired(t, s, "a", 0)
	a2 := fired(t, s, "a", 1)
	b := fired(t, s, "b", 2)
	d.Pass(context.Background())
	assert.Equal(t, Assigned, get(t, s, a.ID).Status)
	assert.Equal(t, Open, get(t, s, a2.ID).Status)
	assert.Equal(t, Assigned, get(t, s, b.ID).Status, "one trigger's turn is its own")
}

func TestATriggersTaskWhoseOneOffIsStartingHoldsItsTurn(t *testing.T) {
	fleet := &fakeFleet{}
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}, block: make(chan struct{})}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	first := fired(t, s, "review", 0)
	second := fired(t, s, "review", 1)
	bodies := waitWarnings(t, s)
	d.Pass(t.Context())
	s.Now = func() time.Time { return at.Add(20 * time.Minute) }
	for range 3 {
		d.Pass(context.Background())
	}
	assert.Equal(t, waitingText(first), last(get(t, s, second.ID)).Text, "the first's one-off is starting, so the second waits")
	close(o.block)
	assert.Empty(t, *bodies)
	passUntil(t, d, func() bool { return get(t, s, first.ID).Assignee != "" })
	for range 3 {
		d.Pass(context.Background())
	}
	spawned, _ := o.snapshot()
	assert.Len(t, spawned, 1, "no one-off is started for the second while the first runs")
	assert.Equal(t, Open, get(t, s, second.ID).Status)
}

func TestAOneOffThatNeverStartsFailsItsTaskAfterMaxAttemptsAndTheNextGoesOn(t *testing.T) {
	fleet := &fakeFleet{}
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}, spawnErr: errors.New(`agent "writer-a" not ready after 1m0s`)}
	c := &countingOneOffs{fakeOneOffs: o}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	d.OneOffs = c
	told := &notices{}
	s.Notify = told.notify
	first := fired(t, s, "review", 0)
	second := fired(t, s, "review", 1)

	var clockMu sync.Mutex
	clock := at.Add(time.Minute)
	s.Now = func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return clock }
	later := func() { clockMu.Lock(); defer clockMu.Unlock(); clock = clock.Add(retrySpawn + time.Second) }
	for n := 1; n < d.MaxAttempts; n++ {
		passUntil(t, d, func() bool { return get(t, s, first.ID).Attempts == n && !d.inFlight(d.spawning, first.ID) })
		for range 3 {
			d.Pass(context.Background())
		}
		assert.Equal(t, n, c.count(), "a failed start is not tried again before the wait is over")
		got := get(t, s, first.ID)
		assert.Equal(t, Open, got.Status, "attempt %d: it is tried again", n)
		assert.Contains(t, last(got).Text, "not ready after 1m0s")
		assert.Equal(t, waitingText(first), last(get(t, s, second.ID)).Text)
		later()
	}
	passUntil(t, d, func() bool { return get(t, s, first.ID).Status == Failed })
	got := get(t, s, first.ID)
	assert.Equal(t, d.MaxAttempts, got.Attempts)
	assert.Equal(t, Failed, last(got).Status)
	assert.Contains(t, last(got).Text, "failed after 3 attempts")
	e, err := s.Get(context.Background(), access.Operator, first.ID)
	require.NoError(t, err)
	assert.Equal(t, FolderArchive, e.Folder)
	require.Len(t, told.all(), 1)
	assert.Contains(t, told.all()[0], "operator: Task "+first.ID+" (Weekly report): failed:")

	passUntil(t, d, func() bool { return get(t, s, second.ID).Attempts == 1 && !d.inFlight(d.spawning, second.ID) })
	assert.Contains(t, last(get(t, s, second.ID)).Text, "(attempt 1 of 3)", "the trigger's next task takes its turn, its attempts its own")
	o.mu.Lock()
	o.spawnErr = nil
	o.mu.Unlock()
	later()
	passUntil(t, d, func() bool { return get(t, s, second.ID).Assignee != "" })
	assert.Equal(t, Assigned, get(t, s, second.ID).Status, "the trigger's next task goes on")
}

// goneSet says which one-offs have no session.
type goneSet struct {
	mu   sync.Mutex
	gone map[string]bool
}

func (g *goneSet) set(name string) { g.mu.Lock(); defer g.mu.Unlock(); g.gone[name] = true }
func (g *goneSet) Gone(_ context.Context, name string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.gone[name]
}

func TestATaskWhoseOneOffWentAwayIsReleasedAndDispatchedAfresh(t *testing.T) {
	fleet := &fakeFleet{}
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}, gone: true}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	g := &goneSet{gone: map[string]bool{}}
	d.Gone = g.Gone
	told := &notices{}
	s.Notify = told.notify
	first := fired(t, s, "review", 0)
	second := fired(t, s, "review", 1)
	passUntil(t, d, func() bool { return get(t, s, first.ID).Assignee == "writer-a" })
	d.Pass(context.Background())
	assert.Equal(t, Assigned, get(t, s, first.ID).Status, "a one-off whose session is there keeps its task")

	g.set("writer-a")
	passUntil(t, d, func() bool { return get(t, s, first.ID).Assignee == "writer-b" })
	got := get(t, s, first.ID)
	assert.Equal(t, 1, got.Attempts)
	var released bool
	for _, e := range got.Log {
		released = released || e.Text == "its one-off writer-a went away while it held the task; released to be dispatched afresh (attempt 1 of 3)"
	}
	assert.True(t, released, "the release is in its log")
	_, killed := o.snapshot()
	assert.Equal(t, []string{"operator writer-a"}, killed, "what is left of the one-off is removed")
	assert.Contains(t, told.all(), "operator: Task "+first.ID+" (Weekly report): its one-off writer-a went away while it held the task; it is dispatched afresh (attempt 1 of 3).")
	assert.Equal(t, Open, get(t, s, second.ID).Status, "the older task, released, keeps its trigger's turn")
}

func TestATaskWhoseOneOffsKeepGoingAwayFailsAndTheNextGoesOn(t *testing.T) {
	fleet := &fakeFleet{}
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}, gone: true}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	g := &goneSet{gone: map[string]bool{}}
	d.Gone = g.Gone
	first := fired(t, s, "review", 0)
	second := fired(t, s, "review", 1)
	names := []string{"writer-a", "writer-b", "writer-c"}
	for i, name := range names {
		passUntil(t, d, func() bool { return get(t, s, first.ID).Assignee == name })
		assert.Equal(t, i, get(t, s, first.ID).Attempts)
		g.set(name)
	}
	passUntil(t, d, func() bool { return get(t, s, first.ID).Status == Failed })
	assert.Equal(t, d.MaxAttempts, get(t, s, first.ID).Attempts)
	passUntil(t, d, func() bool { return get(t, s, second.ID).Assignee == "writer-d" })
	passUntil(t, d, func() bool { return get(t, s, first.ID).Removed })
	_, killed := o.snapshot()
	assert.Len(t, killed, 3, "each one-off that went away is removed")
}

func TestAnOperatorLaunchedAgentsExitReleasesTaskOnDispatchPass(t *testing.T) {
	ctx := t.Context()
	fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "bee", Tags: []string{"r"}, Account: "sub", Running: true}}}
	d, s := dispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true})
	first := fired(t, s, "review", 0)
	second := fired(t, s, "review", 1)
	d.Pass(ctx)
	running, err := s.Report(ctx, access.Agent("bee"), first.ID, Report{Status: Running, Turn: "current"})
	require.NoError(t, err)
	d.Gone = func(context.Context, string) bool { return false }
	d.Pass(ctx)
	require.Equal(t, running, get(t, s, first.ID))
	d.Gone = func(_ context.Context, name string) bool { return name == "bee" }
	d.Pass(ctx)
	got := get(t, s, first.ID)
	require.Equal(t, Open, got.Status)
	require.Empty(t, got.Assignee)
	require.Empty(t, got.ReportTurn)
	require.Zero(t, got.Attempts)
	require.Contains(t, last(got).Text, "agent bee exited")
	require.Equal(t, Pao, last(got).By)
	require.Len(t, fleet.sent("bee"), 1)
	fleet.candidates[0].Name = "next"
	d.Pass(ctx)
	require.Equal(t, "next", get(t, s, first.ID).Assignee)
	require.Empty(t, get(t, s, second.ID).Assignee)
}

func TestAgentExitCannotOverrideAReportDuringProbe(t *testing.T) {
	for _, status := range []Status{Done, Running} {
		t.Run(string(status), func(t *testing.T) {
			fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "bee", Tags: []string{"r"}, Account: "sub", Running: true}}}
			d, s := dispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true})
			job := fired(t, s, "review", 0)
			d.Pass(t.Context())
			d.Gone = func(ctx context.Context, name string) bool {
				_, err := s.Report(ctx, access.Agent(name), job.ID, Report{Status: status, Turn: "last"})
				require.NoError(t, err)
				return true
			}
			d.Pass(t.Context())
			require.Equal(t, status, get(t, s, job.ID).Status)
			if status == Running {
				require.NoError(t, s.NoteInterruption("bee", "last"))
				d.Gone = func(context.Context, string) bool { return true }
				d.Pass(t.Context())
				require.True(t, get(t, s, job.ID).Interrupted)
			}
		})
	}
}

func TestAStartingOneOffHoldsItsTriggersTurnAgainstAHigherPriority(t *testing.T) {
	fleet := &fakeFleet{}
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}, block: make(chan struct{})}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	first := fired(t, s, "review", 0)
	d.Pass(context.Background())
	require.True(t, d.inFlight(d.spawning, first.ID))
	n := withPriority(newTask("r"), "high")
	n.Trigger = "review"
	urgent, err := s.Create(context.Background(), access.Operator, n)
	require.NoError(t, err)
	for range 3 {
		d.Pass(context.Background())
	}
	close(o.block)
	passUntil(t, d, func() bool { return get(t, s, first.ID).Assignee != "" })
	spawned, _ := o.snapshot()
	assert.Len(t, spawned, 1, "a later task sorted first by its priority still waits for the one whose one-off is starting")
	assert.Equal(t, Open, get(t, s, urgent.ID).Status)
}

func TestAReleasedTaskHoldsItsTriggersTurnUntilItsOneOffIsRemoved(t *testing.T) {
	fleet := &fakeFleet{}
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	first := fired(t, s, "review", 0)
	second := fired(t, s, "review", 1)
	passUntil(t, d, func() bool { return get(t, s, first.ID).Assignee == "writer-a" })
	o.mu.Lock()
	o.killErr = errors.New("kill refused")
	o.mu.Unlock()
	_, err := s.Release(context.Background(), access.Operator, first.ID, "")
	require.NoError(t, err)
	for range 5 {
		d.Pass(context.Background())
	}
	d.Wait()
	assert.True(t, get(t, s, first.ID).Released, "its one-off may still work, not yet removed")
	spawned, _ := o.snapshot()
	assert.Len(t, spawned, 1, "no one-off starts for the next while the released one's is still there")
	assert.Equal(t, Open, get(t, s, second.ID).Status)
}

func TestInterruptedOneOffWaitsForReconciliation(t *testing.T) {
	ctx := t.Context()
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}, gone: true}
	d, s := oneOffDispatcher(t, opGrants("r"), &fakeFleet{}, headroomOf{"sub": true}, o)
	job := fired(t, s, "review", 0)
	passUntil(t, d, func() bool { return get(t, s, job.ID).Assignee == "writer-a" })
	_, err := s.Report(ctx, access.Agent("writer-a"), job.ID, Report{Status: Running, Turn: "turn"})
	require.NoError(t, err)
	// A notice can arrive after the dispatcher read its snapshot.
	d.Gone = func(context.Context, string) bool {
		require.NoError(t, s.NoteInterruption("writer-a", "turn"))
		return true
	}
	d.Pass(ctx)
	d.Gone = nil
	a := newAnswering()
	a.stop("writer-a")
	d.Responsive = a
	d.Pass(ctx)
	d.Wait()
	got := get(t, s, job.ID)
	require.True(t, got.Interrupted)
	require.Equal(t, Running, got.Status)
	require.Equal(t, "writer-a", got.Assignee)
	require.Zero(t, got.Attempts)
	_, killed := o.snapshot()
	require.Empty(t, killed)
	released, err := s.Release(ctx, access.Operator, job.ID, "checked previous changes")
	require.NoError(t, err)
	require.False(t, released.Interrupted)
	passUntil(t, d, func() bool { return get(t, s, job.ID).Assignee == "writer-b" })
	require.NoError(t, s.NoteInterruption("writer-a", "turn"))
	require.False(t, get(t, s, job.ID).Interrupted)
}

func TestInterruptedScheduleSurvivesRestart(t *testing.T) {
	ctx := t.Context()
	fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "bee", Tags: []string{"r"}, Account: "sub", Running: true}}}
	budget := headroomOf{"sub": true}
	d, s := dispatcher(t, opGrants("r"), fleet, budget)
	first := fired(t, s, "review", 0)
	second := fired(t, s, "review", 1)
	d.Pass(ctx)
	_, err := s.Report(ctx, access.Agent("bee"), first.ID, Report{Status: Running, Turn: "current"})
	require.NoError(t, err)
	require.NoError(t, s.NoteInterruption("bee", "current"))
	_, err = s.Comment(ctx, access.Operator, first.ID, "inspect the previous edit")
	require.NoError(t, err)
	s.Store = &Store{Root: s.Store.Root}
	d = NewDispatcher(s, fleet, budget)
	d.Pass(ctx)
	d.Pass(ctx)
	got := get(t, s, first.ID)
	require.True(t, got.Interrupted)
	require.Equal(t, Running, got.Status)
	require.Equal(t, Open, get(t, s, second.ID).Status)
	require.Len(t, fleet.sent("bee"), 1)
	finish(t, s, first)
	require.False(t, get(t, s, first.ID).Interrupted)
	d.Pass(ctx)
	require.Equal(t, Assigned, get(t, s, second.ID).Status)
	require.Len(t, fleet.sent("bee"), 2)
}

func TestDispatchTickerDetectsExitWithoutDelivery(t *testing.T) {
	fleet := &fakeFleet{}
	d, s := dispatcher(t, opGrants("r"), fleet, headroomOf{})
	job := assignedTask(t, s, "worker")
	checks := 0
	d.Gone = func(context.Context, string) bool {
		checks++
		return checks > 1
	}
	ctx, cancel := context.WithCancel(t.Context())
	d.Start(ctx, 10*time.Millisecond)
	defer d.Wait()
	defer cancel()
	require.Eventually(t, func() bool {
		got, _, err := s.Store.Get(job.ID)
		return err == nil && got.Status == Open && got.Assignee == ""
	}, 3*time.Second, 10*time.Millisecond)
	require.Empty(t, fleet.sent("worker"))
}
