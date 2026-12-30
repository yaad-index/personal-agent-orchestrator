package task

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// answering says which one-offs wait on the operator and which have stopped
// answering.
type answering struct {
	mu      sync.Mutex
	asking  map[string]bool
	stopped map[string]bool
}

func newAnswering() *answering {
	return &answering{asking: map[string]bool{}, stopped: map[string]bool{}}
}

func (a *answering) ask(name string, on bool) { a.mu.Lock(); defer a.mu.Unlock(); a.asking[name] = on }
func (a *answering) stop(name string)         { a.mu.Lock(); defer a.mu.Unlock(); a.stopped[name] = true }

func (a *answering) Asking(name string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.asking[name]
}

func (a *answering) Unresponsive(name string, _ time.Time) (time.Duration, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return 11 * time.Minute, a.stopped[name] && !a.asking[name]
}

func logHas(tk Task, text string) int {
	n := 0
	for _, e := range tk.Log {
		if e.By == Pao && e.Text == text {
			n++
		}
	}
	return n
}

func TestATaskWhoseOneOffAsksTheOperatorGivesUpItsTriggersTurn(t *testing.T) {
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r"), &fakeFleet{}, headroomOf{"sub": true}, o)
	a := newAnswering()
	d.Responsive = a
	first := fired(t, s, "review", 0)
	second := fired(t, s, "review", 1)
	third := fired(t, s, "review", 2)
	passUntil(t, d, func() bool { return get(t, s, first.ID).Assignee == "writer-a" })
	d.Pass(context.Background())
	assert.Equal(t, Open, get(t, s, second.ID).Status, "a one-off at work holds its trigger's turn")

	a.ask("writer-a", true)
	passUntil(t, d, func() bool { return get(t, s, second.ID).Assignee == "writer-b" })
	got := get(t, s, first.ID)
	assert.Equal(t, Assigned, got.Status, "the asking one-off keeps its task, so the answer reaches it")
	assert.Equal(t, "writer-a", got.Assignee)
	assert.Zero(t, got.Attempts, "waiting on the operator is no failed try")
	assert.Equal(t, 1, logHas(got, "its one-off writer-a waits on the operator's answer, so it gives up its trigger's turn: the trigger's next task goes on"))
	d.Pass(context.Background())
	assert.Equal(t, 1, logHas(get(t, s, first.ID), parkedNote("writer-a")), "noted once")
	assert.Equal(t, Open, get(t, s, third.ID).Status, "the next task holds the turn now")
	assert.Equal(t, waitingText(second), last(get(t, s, third.ID)).Text)

	a.ask("writer-a", false)
	finish(t, s, second)
	passUntil(t, d, func() bool { return get(t, s, third.ID).Assignee != "" })
	assert.Equal(t, Assigned, get(t, s, first.ID).Status, "answered, the parked task runs on beside the turn")
	assert.Equal(t, "writer-a", get(t, s, first.ID).Assignee)
	_, killed := o.snapshot()
	assert.NotContains(t, killed, "operator writer-a", "the parked one-off is never removed for waiting")
}

func TestAnOperatorLaunchedAssigneeAskingTheOperatorKeepsItsTriggersTurn(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{
		{Profile: "writer", Name: "bee", Tags: []string{"r"}, Account: "sub", Running: true},
		{Profile: "writer", Name: "wasp", Tags: []string{"r"}, Account: "sub", Running: true},
	}}
	d, s := dispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true})
	a := newAnswering()
	a.ask("bee", true)
	a.ask("wasp", true)
	a.stop("bee")
	a.stop("wasp")
	d.Responsive = a
	first := fired(t, s, "review", 0)
	second := fired(t, s, "review", 1)
	d.Pass(context.Background())
	d.Pass(context.Background())
	got := get(t, s, first.ID)
	assert.Equal(t, Assigned, got.Status)
	assert.Zero(t, got.Attempts, "a question protects the assignment")
	assert.Zero(t, logHas(got, parkedNote(got.Assignee)))
	assert.Equal(t, Open, get(t, s, second.ID).Status, "nor does its task give up the turn")
}

func TestATaskOfNoTriggerIsNotParked(t *testing.T) {
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r"), &fakeFleet{}, headroomOf{"sub": true}, o)
	a := newAnswering()
	a.ask("writer-a", true)
	d.Responsive = a
	tk := fired(t, s, "", 0)
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee == "writer-a" })
	d.Pass(context.Background())
	assert.Zero(t, logHas(get(t, s, tk.ID), parkedNote("writer-a")), "it has no turn to give up")
}

func TestATaskWhoseOneOffStoppedAnsweringIsGivenBack(t *testing.T) {
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}, gone: true}
	d, s := oneOffDispatcher(t, opGrants("r"), &fakeFleet{}, headroomOf{"sub": true}, o)
	a := newAnswering()
	d.Responsive = a
	told := &notices{}
	s.Notify = told.notify
	first := fired(t, s, "review", 0)
	second := fired(t, s, "review", 1)
	passUntil(t, d, func() bool { return get(t, s, first.ID).Assignee == "writer-a" })

	a.stop("writer-a")
	passUntil(t, d, func() bool { return get(t, s, first.ID).Assignee == "writer-b" })
	got := get(t, s, first.ID)
	assert.Equal(t, 1, got.Attempts)
	why := "writer-a stopped answering for 11m0s; released to be dispatched afresh (attempt 1 of 3)"
	assert.Equal(t, 1, logHas(got, why))
	_, killed := o.snapshot()
	assert.Equal(t, []string{"operator writer-a"}, killed, "the one-off is removed")

	assert.Equal(t, Open, get(t, s, second.ID).Status, "the task given back keeps its trigger's turn")

	a.stop("writer-b")
	passUntil(t, d, func() bool { return get(t, s, first.ID).Assignee == "writer-c" })
	a.stop("writer-c")
	passUntil(t, d, func() bool { return get(t, s, first.ID).Status == Failed })
	assert.Equal(t, d.MaxAttempts, get(t, s, first.ID).Attempts)
	assert.Contains(t, told.all(), "operator: Task "+first.ID+" (Weekly report): failed: writer-c stopped answering for 11m0s, and pao gave up after 3 attempts.")
	passUntil(t, d, func() bool { return get(t, s, second.ID).Assignee == "writer-d" })
}

func TestIdleOperatorLaunchedAgentLosesItsBlockedTask(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Name: "bee", Tags: []string{"r"}, Account: "sub", Running: true}}}
	d, s := dispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true})
	d.MaxAttempts = 2
	a := newAnswering()
	d.Responsive = a
	item := fired(t, s, "", 0)
	d.Pass(t.Context())
	item = get(t, s, item.ID)
	require.Equal(t, "bee", item.Assignee)
	told := &notices{}
	s.Notify = told.notify
	a.stop("bee")
	for attempt := 1; attempt <= d.MaxAttempts; attempt++ {
		item.Status = Blocked
		require.NoError(t, s.Store.Put(FolderOpen, item))
		d.Pass(t.Context())
		item = get(t, s, item.ID)
		require.Empty(t, item.Assignee)
		require.Equal(t, attempt, item.Attempts)
		assert.Len(t, fleet.sent("bee"), attempt)
		if attempt < d.MaxAttempts {
			assert.Contains(t, last(item).Text, "attempt 1 of 2")
			require.Equal(t, Open, item.Status)
			d.Pass(t.Context())
			item = get(t, s, item.ID)
			require.Equal(t, "bee", item.Assignee)
		}
	}
	assert.Equal(t, Failed, item.Status)
	assert.Contains(t, told.all(), "operator: Task "+item.ID+" (Weekly report): failed: bee stopped answering for 11m0s, and pao gave up after 2 attempts.")
}

func TestAOneOffWaitingOnTheOperatorIsNotUnresponsiveHere(t *testing.T) {
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r"), &fakeFleet{}, headroomOf{"sub": true}, o)
	a := newAnswering()
	d.Responsive = a
	tk := fired(t, s, "review", 0)
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee == "writer-a" })
	a.ask("writer-a", true)
	d.Pass(context.Background())
	d.Pass(context.Background())
	got := get(t, s, tk.ID)
	assert.Zero(t, got.Attempts, "only the Responsiveness says stopped; this one does not")
	assert.Equal(t, "writer-a", got.Assignee)
}

func TestAParkedOneOffsFolderHoldsTheTurnAndTheOperatorIsToldOnce(t *testing.T) {
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r"), &fakeFleet{}, headroomOf{"sub": true}, o)
	a := newAnswering()
	d.Responsive = a
	s.Carries = func(string) []string { return []string{"r", "notes"} }
	var held, wanted []string
	d.FolderClash = func(h, w []string) (string, bool) {
		held, wanted = h, w
		return "notes", true
	}
	var warned []string
	d.Warn = func(text string) { warned = append(warned, text) }
	first := fired(t, s, "review", 0)
	second := fired(t, s, "review", 1)
	passUntil(t, d, func() bool { return get(t, s, first.ID).Assignee == "writer-a" })
	a.ask("writer-a", true)
	d.Pass(context.Background())
	d.Pass(context.Background())
	d.Wait()

	got := get(t, s, second.ID)
	assert.Equal(t, Open, got.Status)
	assert.Empty(t, got.Assignee)
	why := "waiting: the one-off writer-a of a parked task of trigger review holds folder notes read-write, which this task's one-off would need"
	assert.Equal(t, why, last(got).Text)
	assert.Equal(t, []string{"r", "notes"}, held, "the parked one-off's tags")
	assert.Equal(t, []string{"r"}, wanted, "the task's tags")
	require.Len(t, warned, 1, "told once")
	assert.Contains(t, warned[0], "Task "+second.ID)
	spawned, _ := o.snapshot()
	assert.Len(t, spawned, 1, "no one-off is started for it")

	d.FolderClash = func([]string, []string) (string, bool) { return "", false }
	passUntil(t, d, func() bool { return get(t, s, second.ID).Assignee == "writer-b" })
}
