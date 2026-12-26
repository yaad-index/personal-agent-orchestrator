package task

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

type fakeOneOffs struct {
	user      string
	mu        sync.Mutex
	recipes   []Recipe
	spawned   []string // "owner recipe -> name"
	killed    []string // "owner name"
	spawnErr  error
	killErr   error
	gone      bool
	forgot    []string
	retained  []string
	keepErr   error // why the copy of a transcript failed
	forgetErr error
	block     chan struct{}
	n         int
	tags      map[string][]string // name -> the tags it was started with beside its recipe's
}

func (f *fakeOneOffs) Recipes() []Recipe { return f.recipes }
func (f *fakeOneOffs) Spawn(_ context.Context, owner access.Subject, recipe, secret, checkout, channel string, tags []string) (core.Profile, error) {
	if f.block != nil {
		<-f.block
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.spawnErr != nil {
		return core.Profile{}, f.spawnErr
	}
	f.n++
	name := recipe + "-" + string(rune('a'+f.n-1))
	entry := owner.String() + " " + recipe + " -> " + name
	if secret != "" {
		entry += " with " + secret
	}
	if checkout != "" {
		entry += " at " + checkout
	}
	if channel != "" {
		entry += " on " + channel
	}
	f.spawned = append(f.spawned, entry)
	if f.tags == nil {
		f.tags = map[string][]string{}
	}
	f.tags[name] = tags
	p := core.Profile{Name: name, Tags: tags, Transcript: core.Transcript{Path: "/transcripts/" + name}}
	for _, r := range f.recipes {
		if r.Name == recipe {
			p.Tags = slices.Concat(r.Tags, tags)
			break
		}
	}
	if f.user != "" {
		p.User = f.user
		p.Tags = append(p.Tags, f.user)
	}
	return p, nil
}

func (f *fakeOneOffs) Forget(agent, transcript string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.forgot = append(f.forgot, agent+" "+transcript)
	return f.forgetErr
}
func (f *fakeOneOffs) Kill(_ context.Context, owner access.Subject, agent, transcript string) (string, bool, error, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if transcript != "" {
		f.retained = append(f.retained, transcript)
	}
	if f.killErr != nil {
		return "", false, nil, f.killErr
	}
	f.killed = append(f.killed, owner.String()+" "+agent)
	return "h-1", f.gone, f.keepErr, nil
}
func (f *fakeOneOffs) snapshot() ([]string, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.spawned...), append([]string(nil), f.killed...)
}

func oneOffDispatcher(t *testing.T, g grants, fleet *fakeFleet, h Headroom, o *fakeOneOffs) (*Dispatcher, *Service) {
	t.Helper()
	d, s := dispatcher(t, g, fleet, h)
	d.OneOffs = o
	return d, s
}

// passUntil runs passes until cond holds: a spawn or a kill runs beside the pass.
func passUntil(t *testing.T, d *Dispatcher, cond func() bool) {
	t.Helper()
	require.Eventually(t, func() bool { d.Pass(context.Background()); return cond() }, 5*time.Second, 10*time.Millisecond)
}

func TestWithNoAgentFreeAOneOffIsSpawnedForTheOwnerAndAssigned(t *testing.T) {
	fleet := &fakeFleet{}
	o := &fakeOneOffs{recipes: []Recipe{{Name: "writer", Tags: []string{"r", "temp"}, Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	tk := create(t, s, access.Operator, "r")
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })

	got := get(t, s, tk.ID)
	assert.Equal(t, "writer-a", got.Assignee)
	assert.True(t, got.OneOff)
	assert.Equal(t, Assigned, got.Status)
	assert.Equal(t, "assigned to writer-a, a one-off from recipe writer", got.Log[len(got.Log)-1].Text)
	spawned, _ := o.snapshot()
	assert.Equal(t, []string{"operator writer -> writer-a"}, spawned, "spawned with the owner as requester")
	require.Eventually(t, func() bool { return len(fleet.sent("writer-a")) == 1 }, 5*time.Second, 10*time.Millisecond, "the brief is delivered just after the assignment is written")
	assert.Contains(t, fleet.sent("writer-a")[0], "You are assigned task "+tk.ID)
	assert.Equal(t, []string{"operator"}, fleet.ownersOf("writer-a"), "the brief is for the task's owner")
}

func TestAnExistingAgentIsPreferredToAOneOff(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Name: "bee", Tags: []string{"r"}, Account: "sub"}}}
	o := &fakeOneOffs{recipes: []Recipe{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	tk := create(t, s, access.Operator, "r")
	d.Pass(context.Background())
	assert.Equal(t, "bee", get(t, s, tk.ID).Assignee)
	spawned, _ := o.snapshot()
	assert.Empty(t, spawned)
}

// TestAOneOffStartsOnlyFromARecipeCarryingEveryTag pins ADR-0107 point 1:
// a recipe that lacks one of the task's tags is not a candidate, even with
// headroom when the one that matches has none. The task waits rather than run
// the wrong recipe's job.
func TestAOneOffStartsOnlyFromARecipeCarryingEveryTag(t *testing.T) {
	o := &fakeOneOffs{recipes: []Recipe{
		{Name: "a-game", Tags: []string{"games"}, Account: "sub"},
		{Name: "b-half", Tags: []string{"r"}, Account: "sub"},
		{Name: "c-review", Tags: []string{"r", "x"}, Account: "spent"},
	}}
	d, s := oneOffDispatcher(t, opGrants("r", "x", "games"), &fakeFleet{}, headroomOf{"sub": true}, o)
	var warned []string
	d.Warn = func(text string) { warned = append(warned, text) }
	tk := create(t, s, access.Operator, "r", "x")
	d.Pass(context.Background())
	d.Pass(context.Background())
	got := get(t, s, tk.ID)
	assert.Equal(t, Open, got.Status)
	assert.Empty(t, got.Assignee)
	assert.Contains(t, got.Log[len(got.Log)-1].Text, "; a recipe that carries its tags has no budget headroom")
	spawned, _ := o.snapshot()
	assert.Empty(t, spawned, "a-game and b-half have headroom, but neither carries every tag of the task")
	require.Len(t, warned, 1)

	o.recipes[2].Account = "sub"
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })
	spawned, _ = o.snapshot()
	assert.Equal(t, []string{"operator c-review -> c-review-a"}, spawned, "once the matching recipe has headroom")
}

func TestWithNoRecipeCarryingItsTagsTheTaskWaitsAndSaysSo(t *testing.T) {
	o := &fakeOneOffs{recipes: []Recipe{{Name: "a-game", Tags: []string{"games"}, Account: "sub"}, {Name: "b-half", Tags: []string{"r"}, Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r", "x", "games"), &fakeFleet{}, headroomOf{"sub": true}, o)
	var warned []string
	d.Warn = func(text string) { warned = append(warned, text) }
	tk := create(t, s, access.Operator, "r", "x")
	d.Pass(context.Background())
	got := get(t, s, tk.ID)
	assert.Equal(t, Open, got.Status)
	assert.Contains(t, got.Log[len(got.Log)-1].Text, "; no recipe carries every one of its tags")
	require.Len(t, warned, 1)
	assert.Contains(t, warned[0], "no one-off can be started for it: no recipe carries every one of its tags.")
	spawned, _ := o.snapshot()
	assert.Empty(t, spawned)
}

func TestWithNoRecipeWithHeadroomTheTaskWaitsAndTheOperatorIsToldOnce(t *testing.T) {
	fleet := &fakeFleet{}
	o := &fakeOneOffs{recipes: []Recipe{{Name: "broke", Tags: []string{"r"}, Account: "spent"}}}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	var warned []string
	d.Warn = func(text string) { warned = append(warned, text) }
	tk := create(t, s, access.Operator, "r")
	d.Pass(context.Background())
	d.Pass(context.Background())
	got := get(t, s, tk.ID)
	assert.Equal(t, Open, got.Status)
	assert.Contains(t, got.Log[len(got.Log)-1].Text, "; a recipe that carries its tags has no budget headroom")
	require.Len(t, warned, 1, "told once, not on every pass")
	assert.Contains(t, warned[0], "Task "+tk.ID+" (Weekly report) waits: no running agent can take it, and no one-off can be started for it: a recipe that carries its tags has no budget headroom")

	o.recipes = nil
	d.Pass(context.Background())
	assert.Contains(t, get(t, s, tk.ID).Log[len(get(t, s, tk.ID).Log)-1].Text, "; no recipe to start a one-off from", "the log follows the reason")
	assert.Len(t, warned, 1)
	spawned, _ := o.snapshot()
	assert.Empty(t, spawned)
}

// TestTheRecipeCarryingLeastBesideTheTaskIsChosen pins ADR-0107 point 2's
// order among the recipes carrying every tag of the task: the fewest tags the
// task does not ask for, then the name.
func TestTheRecipeCarryingLeastBesideTheTaskIsChosen(t *testing.T) {
	recipes := []Recipe{
		{Name: "a-none", Tags: []string{"temp"}, Account: "sub"},
		{Name: "b-wide", Tags: []string{"r", "extra1", "extra2"}, Account: "sub"},
		{Name: "c-opus", Tags: []string{"r", "opus"}, Account: "sub"},
		{Name: "d-bare", Tags: []string{"r"}, Account: "sub"},
		{Name: "e-bare", Tags: []string{"r"}, Account: "sub"},
	}
	for tags, want := range map[string]string{
		"r":        "d-bare", // c-opus and b-wide carry r too, with more beside it; e-bare ties and loses on name
		"r opus":   "c-opus", // the selection tag picks the recipe carrying it
		"r extra1": "b-wide", // only b-wide carries both, though it carries the most beside them
	} {
		t.Run(tags, func(t *testing.T) {
			o := &fakeOneOffs{recipes: recipes}
			d, s := oneOffDispatcher(t, opGrants(), &fakeFleet{}, headroomOf{"sub": true}, o)
			tk := create(t, s, access.Operator, strings.Fields(tags)...)
			passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })
			spawned, _ := o.snapshot()
			require.Len(t, spawned, 1)
			assert.Equal(t, "operator "+want+" -> "+want+"-a", spawned[0])
		})
	}
}

// TestAnAgentOwnersOneOffStartsOnlyFromARecipeWhoseTagsItHolds pins ADR-0107
// point 2: the owner holds every tag the one-off will carry, the recipe's
// included, read afresh at each pass.
func TestAnAgentOwnersOneOffStartsOnlyFromARecipeWhoseTagsItHolds(t *testing.T) {
	g := grants{"agent:boss": {tagGrant("agent:boss", "r")}, "operator": {tagGrant("operator", "r")}}
	o := &fakeOneOffs{recipes: []Recipe{{Name: "a-ha", Tags: []string{"r", "ha"}, Account: "sub"}, {Name: "b-plain", Tags: []string{"r", "temp"}, Account: "sub"}}}
	d, s := oneOffDispatcher(t, g, &fakeFleet{}, headroomOf{"sub": true}, o)
	var warned []string
	d.Warn = func(text string) { warned = append(warned, text) }
	tk := create(t, s, access.Agent("boss"), "r")
	d.Pass(context.Background())
	got := get(t, s, tk.ID)
	assert.Equal(t, Open, got.Status)
	last := got.Log[len(got.Log)-1].Text
	assert.Contains(t, last, "every recipe that carries its tags is excluded: its owner does not hold every tag of any of them")
	assert.NotContains(t, last, "a-ha", "which recipes exist is not for the owner's log")
	require.Len(t, warned, 1)
	assert.Contains(t, warned[0], "(a-ha (ha), b-plain (temp))", "the operator is told which, and the recipe's own tag is held too, not only the task's")

	g["agent:boss"] = append(g["agent:boss"], tagGrant("agent:boss", "ha"))
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })
	spawned, _ := o.snapshot()
	assert.Equal(t, []string{"agent:boss a-ha -> a-ha-a"}, spawned, "once it holds ha, read afresh")
}

func TestAFailedSpawnIsNotedAndTheTaskStaysOpen(t *testing.T) {
	fleet := &fakeFleet{}
	o := &fakeOneOffs{recipes: []Recipe{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}, spawnErr: errors.New("request denied: operator said no")}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	tk := create(t, s, access.Operator, "r")
	passUntil(t, d, func() bool {
		l := get(t, s, tk.ID).Log
		return len(l) > 0 && l[len(l)-1].By == Pao
	})
	got := get(t, s, tk.ID)
	assert.Equal(t, Open, got.Status)
	assert.Equal(t, "waiting: a one-off from recipe writer could not be started: request denied: operator said no (attempt 1 of 3)", got.Log[len(got.Log)-1].Text)
}

func TestOneSpawnAtATimePerTask(t *testing.T) {
	fleet := &fakeFleet{}
	o := &fakeOneOffs{recipes: []Recipe{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}, block: make(chan struct{})}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	tk := create(t, s, access.Operator, "r")
	for range 5 {
		d.Pass(context.Background())
	}
	close(o.block)
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })
	spawned, _ := o.snapshot()
	assert.Len(t, spawned, 1, "passes while a spawn is under way start no other")
}

func TestAOneOffWhoseTaskWentElsewhereIsKilled(t *testing.T) {
	fleet := &fakeFleet{}
	base := &fakeOneOffs{recipes: []Recipe{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}}
	o := &orderedOneOffs{fakeOneOffs: base, release: make(chan struct{})}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, base)
	d.OneOffs = o
	tk := create(t, s, access.Operator, "r")
	d.Pass(context.Background())
	require.Eventually(t, func() bool { return len(o.order()) == 1 }, 5*time.Second, 5*time.Millisecond)
	_, err := s.Cancel(context.Background(), access.Operator, tk.ID, "")
	require.NoError(t, err)
	close(o.release)
	require.Eventually(t, func() bool { _, k := o.snapshot(); return len(k) == 1 }, 5*time.Second, 10*time.Millisecond)
	_, killed := o.snapshot()
	assert.Equal(t, []string{"operator writer-a"}, killed)
	assert.Empty(t, get(t, s, tk.ID).Assignee)
}

func TestAOneOffThatCannotBeToldIsKilledAndTheTaskOpenAgain(t *testing.T) {
	fleet := &fakeFleet{fail: map[string]error{"writer-a": errors.New("not ready")}}
	o := &fakeOneOffs{recipes: []Recipe{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	tk := create(t, s, access.Operator, "r")
	d.Pass(context.Background())
	require.Eventually(t, func() bool { _, k := o.snapshot(); return len(k) == 1 }, 5*time.Second, 10*time.Millisecond)
	got := get(t, s, tk.ID)
	assert.Equal(t, Open, got.Status)
	assert.Empty(t, got.Assignee)
	assert.False(t, got.OneOff == true && got.Assignee == "writer-a")
}

func TestAOneOffWhoseTranscriptCouldNotBeKeptSaysSo(t *testing.T) {
	fleet := &fakeFleet{}
	o := &fakeOneOffs{recipes: []Recipe{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}, keepErr: errors.New("no such file")}
	g := opGrants("r")
	g["agent:boss"] = []access.Grant{tagGrant("agent:boss", "r")}
	d, s := oneOffDispatcher(t, g, fleet, headroomOf{"sub": true}, o)
	tk := create(t, s, access.Agent("boss"), "r")
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })
	_, err := s.Report(context.Background(), access.Agent("writer-a"), tk.ID, Report{Status: Done})
	require.NoError(t, err)
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Removed })
	got := get(t, s, tk.ID)
	assert.Equal(t, "one-off writer-a removed; its outputs are in harvest h-1; its transcript could NOT be kept for audit: no such file", got.Log[len(got.Log)-1].Text)
}

func TestAOneOffIsKilledWhenItsTaskIsOverAndTheHarvestNoted(t *testing.T) {
	for _, end := range []string{"done", "canceled"} {
		fleet := &fakeFleet{}
		o := &fakeOneOffs{recipes: []Recipe{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}}
		g := opGrants("r")
		g["agent:boss"] = []access.Grant{tagGrant("agent:boss", "r")}
		d, s := oneOffDispatcher(t, g, fleet, headroomOf{"sub": true}, o)
		tk := create(t, s, access.Agent("boss"), "r")
		passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })
		if end == "done" {
			_, err := s.Report(context.Background(), access.Agent("writer-a"), tk.ID, Report{Status: Done})
			require.NoError(t, err)
		} else {
			_, err := s.Cancel(context.Background(), access.Agent("boss"), tk.ID, "")
			require.NoError(t, err)
		}
		passUntil(t, d, func() bool { return get(t, s, tk.ID).Removed })
		_, killed := o.snapshot()
		assert.Equal(t, []string{"agent:boss writer-a"}, killed, "%s: killed with the owner as requester", end)
		got := get(t, s, tk.ID)
		assert.Equal(t, "one-off writer-a removed; its outputs are in harvest h-1; its transcript is kept with it for audit", got.Log[len(got.Log)-1].Text, end)
		for range 3 {
			d.Pass(context.Background())
		}
		_, killed = o.snapshot()
		assert.Len(t, killed, 1, "%s: killed once", end)
	}
}

func TestAConfiguredAssigneeIsNeverKilled(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Name: "bee", Tags: []string{"r"}, Account: "sub"}}}
	o := &fakeOneOffs{}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	tk := create(t, s, access.Operator, "r")
	d.Pass(context.Background())
	_, err := s.Report(context.Background(), access.Agent("bee"), tk.ID, Report{Status: Done})
	require.NoError(t, err)
	for range 3 {
		d.Pass(context.Background())
	}
	time.Sleep(50 * time.Millisecond)
	_, killed := o.snapshot()
	assert.Empty(t, killed)
}

func TestARefusedKillIsNotedAndNotRetriedAtOnce(t *testing.T) {
	fleet := &fakeFleet{}
	o := &fakeOneOffs{recipes: []Recipe{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	tk := create(t, s, access.Operator, "r")
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })
	o.mu.Lock()
	o.killErr = errors.New("request denied")
	o.mu.Unlock()
	_, err := s.Report(context.Background(), access.Agent("writer-a"), tk.ID, Report{Status: Failed})
	require.NoError(t, err)
	passUntil(t, d, func() bool {
		l := get(t, s, tk.ID).Log
		return l[len(l)-1].Text == "one-off writer-a could not be removed: request denied"
	})
	o.mu.Lock()
	o.killErr = nil
	o.mu.Unlock()
	for range 3 {
		d.Pass(context.Background())
	}
	time.Sleep(50 * time.Millisecond)
	assert.False(t, get(t, s, tk.ID).Removed, "not retried before the wait is over")

	s.Now = func() time.Time { return at.Add(retryRemoval + time.Second) }
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Removed })
}

func TestAOneOffAlreadyGoneIsNotedSo(t *testing.T) {
	fleet := &fakeFleet{}
	o := &fakeOneOffs{recipes: []Recipe{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	tk := create(t, s, access.Operator, "r")
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })
	o.gone = true
	_, err := s.Report(context.Background(), access.Agent("writer-a"), tk.ID, Report{Status: Done})
	require.NoError(t, err)
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Removed })
	got := get(t, s, tk.ID)
	assert.Equal(t, "one-off writer-a was already gone", got.Log[len(got.Log)-1].Text)
}

type quiet map[string]bool

func (q quiet) Stalled(agent string) (time.Time, bool) { return time.Time{}, q[agent] }

func TestAQuietAssigneeIsNotedOnceAndAgainWhenActive(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Name: "bee", Tags: []string{"r"}, Account: "sub"}}}
	d, s := dispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true})
	q := quiet{}
	d.Liveness = q
	tk := create(t, s, access.Operator, "r")
	d.Pass(context.Background())
	d.Pass(context.Background())
	notes := func() []string {
		var out []string
		for _, e := range get(t, s, tk.ID).Log {
			if e.By == Pao && e.Kind == EntryLog {
				out = append(out, e.Text)
			}
		}
		return out
	}
	assert.Empty(t, notes(), "an active assignee is not noted")
	q["bee"] = true
	for range 3 {
		d.Pass(context.Background())
	}
	assert.Equal(t, []string{"assignee bee has gone quiet"}, notes())
	q["bee"] = false
	d.Pass(context.Background())
	d.Pass(context.Background())
	assert.Equal(t, []string{"assignee bee has gone quiet", "assignee bee is active again"}, notes())
}

func TestACanceledTasksAssigneeIsToldToStop(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Name: "bee", Tags: []string{"r"}, Account: "sub"}}}
	d, s := dispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true})
	s.Tell = fleet.Deliver
	tk := create(t, s, access.Operator, "r")
	d.Pass(context.Background())
	_, err := s.Cancel(context.Background(), access.Operator, tk.ID, "not needed")
	require.NoError(t, err)
	require.Len(t, fleet.sent("bee"), 2)
	assert.Equal(t, "Task "+tk.ID+" (Weekly report) was canceled by operator. Stop working on it. Reason: not needed", fleet.sent("bee")[1])
}

func TestRemoveKillsOnlyAFinishedOneOff(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Name: "bee", Tags: []string{"r"}, Account: "sub"}}}
	o := &fakeOneOffs{recipes: []Recipe{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	running := create(t, s, access.Operator, "r")
	d.Pass(context.Background())
	require.Equal(t, "bee", get(t, s, running.ID).Assignee)
	// A configured agent's finished task, and a one-off's task still running.
	_, err := s.Report(context.Background(), access.Agent("bee"), running.ID, Report{Status: Done})
	require.NoError(t, err)
	live := create(t, s, access.Operator, "r")
	tk := get(t, s, live.ID)
	tk.Assignee, tk.Status, tk.OneOff = "writer-z", Running, true
	require.NoError(t, s.Store.Put(FolderOpen, tk))
	for _, id := range []string{running.ID, live.ID} {
		require.True(t, d.begin(d.removing, id))
		d.remove(context.Background(), id)
	}
	_, killed := o.snapshot()
	assert.Empty(t, killed)
}

func TestAQuietAssigneeIsNotNotedTwiceAcrossItsOwnReports(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Name: "bee", Tags: []string{"r"}, Account: "sub"}}}
	d, s := dispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true})
	d.Liveness = quiet{"bee": true}
	tk := create(t, s, access.Operator, "r")
	d.Pass(context.Background())
	d.Pass(context.Background())
	_, err := s.Report(context.Background(), access.Agent("bee"), tk.ID, Report{Log: "still here"})
	require.NoError(t, err)
	d.Pass(context.Background())
	n := 0
	for _, e := range get(t, s, tk.ID).Log {
		if e.Text == "assignee bee has gone quiet" {
			n++
		}
	}
	assert.Equal(t, 1, n)
}

func TestWhileAOneOffStartsTheTaskWaitsForIt(t *testing.T) {
	fleet := &fakeFleet{}
	o := &fakeOneOffs{recipes: []Recipe{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}, block: make(chan struct{})}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	tk := create(t, s, access.Operator, "r")
	d.Pass(context.Background())
	// An agent frees up while the one-off is starting: the task is the one-off's.
	fleet.mu.Lock()
	fleet.candidates = []Candidate{{Name: "bee", Tags: []string{"r"}, Account: "sub"}}
	fleet.mu.Unlock()
	d.Pass(context.Background())
	assert.Empty(t, get(t, s, tk.ID).Assignee)
	close(o.block)
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })
	assert.Equal(t, "writer-a", get(t, s, tk.ID).Assignee)
}

func TestAFailedSpawnIsNotTriedAgainBeforeTheWaitIsOver(t *testing.T) {
	fleet := &fakeFleet{}
	o := &fakeOneOffs{recipes: []Recipe{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}, spawnErr: errors.New("request denied")}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	tk := create(t, s, access.Operator, "r")
	var attempts int
	o2 := &countingOneOffs{fakeOneOffs: o}
	d.OneOffs = o2
	passUntil(t, d, func() bool { l := get(t, s, tk.ID).Log; return len(l) > 0 && l[len(l)-1].By == Pao })
	for range 5 {
		d.Pass(context.Background())
	}
	time.Sleep(50 * time.Millisecond)
	attempts = o2.count()
	assert.Equal(t, 1, attempts, "a refused spawn is not asked again on every pass")

	o.mu.Lock()
	o.spawnErr = nil
	o.mu.Unlock()
	s.Now = func() time.Time { return at.Add(retrySpawn + time.Second) }
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })
	assert.Equal(t, 2, o2.count())
}

type countingOneOffs struct {
	*fakeOneOffs
	mu     sync.Mutex
	spawns int
	gate   chan struct{} // when set, a spawn waits for it to be closed
}

func (c *countingOneOffs) Spawn(ctx context.Context, owner access.Subject, recipe, secret, checkout, channel string, tags []string) (core.Profile, error) {
	c.mu.Lock()
	c.spawns++
	gate := c.gate
	c.mu.Unlock()
	if gate != nil {
		<-gate
	}
	return c.fakeOneOffs.Spawn(ctx, owner, recipe, secret, checkout, channel, tags)
}

func (c *countingOneOffs) count() int { c.mu.Lock(); defer c.mu.Unlock(); return c.spawns }

// TestARunningOneOffIsPausedWhenItsOwnerLosesOneOfItsRecipesTags pins
// ADR-0068 point 6 for the whole run: a one-off confers its recipe's tags as
// well as its task's, so each is checked against its owner at every pass, not
// only at its launch.
func TestARunningOneOffIsPausedWhenItsOwnerLosesOneOfItsRecipesTags(t *testing.T) {
	g := grants{"agent:boss": {tagGrant("agent:boss", "r"), tagGrant("agent:boss", "ha")}, "operator": {tagGrant("operator", "r")}}
	o := &fakeOneOffs{user: "alice", recipes: []Recipe{{Name: "a-ha", Tags: []string{"r", "ha"}, Account: "sub"}}}
	fleet := &fakeFleet{}
	d, s := oneOffDispatcher(t, g, fleet, headroomOf{"sub": true}, o)
	// The user passes down without a Spawn grant on alice (ADR-0078).
	d.UserOf = func(string) string { return "alice" }
	s.Carries = func(agent string) []string {
		switch agent {
		case "boss", "a-ha-a":
			return []string{"r", "ha", "alice"}
		}
		return nil
	}
	var warned []string
	d.Warn = func(text string) { warned = append(warned, text) }
	tk := create(t, s, access.Agent("boss"), "r")
	d.Pass(t.Context())
	d.Wait()
	require.Equal(t, Assigned, get(t, s, tk.ID).Status, "handoff with inherited owner tag")
	require.Len(t, fleet.sent("a-ha-a"), 1)
	d.Pass(context.Background())
	assert.Equal(t, Assigned, get(t, s, tk.ID).Status, "its owner holds every tag it carries")

	g["agent:boss"] = []access.Grant{tagGrant("agent:boss", "r")} // ha, the recipe's, taken away
	d.Pass(context.Background())
	got := get(t, s, tk.ID)
	assert.Equal(t, Paused, got.Status, "the task asks only for r, but its one-off carries ha")
	assert.Contains(t, got.Log[len(got.Log)-1].Text, `no longer holds tag "ha"; its one-off is stopped`)
	require.Len(t, warned, 1)
	passUntil(t, d, func() bool { _, killed := o.snapshot(); return len(killed) == 1 })
}

// TestAOneOffForASecretStartsOnlyFromARecipeCarryingOneOfItsTags pins
// ADR-0107 point 3: a recipe that carries none of the attached secret's tags
// cannot deliver it, so it is not a candidate; a secret that lists no tags
// excludes no recipe. The secret's tags are read at each pass, so a change
// made after the task was created binds too.
func TestAOneOffForASecretStartsOnlyFromARecipeCarryingOneOfItsTags(t *testing.T) {
	plain := Recipe{Name: "a-plain", Tags: []string{"r"}, Account: "sub"}
	vault := Recipe{Name: "b-vault", Tags: []string{"r", "vault"}, Account: "sub"}
	for name, c := range map[string]struct {
		recipes    []Recipe
		secretTags []string
		want       string // the recipe spawned, or "" for a task that waits
	}{
		"untagged: no recipe may be given it, the task waits": {[]Recipe{plain, vault}, nil, ""},
		"one of its tags carried":                             {[]Recipe{plain, vault}, []string{"vault", "other"}, "b-vault"},
		"none carried: the task waits":                        {[]Recipe{plain}, []string{"vault"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			o := &fakeOneOffs{recipes: c.recipes}
			d, s := oneOffDispatcher(t, opGrants("r", "vault"), &fakeFleet{}, headroomOf{"sub": true}, o)
			var warned []string
			d.Warn = func(text string) { warned = append(warned, text) }
			n := newTask("r")
			n.Attachments.Secret = "report-api"
			tk, err := s.Create(context.Background(), access.Operator, n)
			require.NoError(t, err)
			s.SecretTags = func(string) []string { return c.secretTags }
			if c.want == "" {
				d.Pass(context.Background())
				got := get(t, s, tk.ID)
				assert.Equal(t, Open, got.Status)
				assert.Contains(t, got.Log[len(got.Log)-1].Text, "; every recipe that carries its tags is excluded: none carries a tag of the attached secret report-api")
				require.Len(t, warned, 1)
				spawned, _ := o.snapshot()
				assert.Empty(t, spawned)
				return
			}
			passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })
			spawned, _ := o.snapshot()
			assert.Equal(t, []string{"operator " + c.want + " -> " + c.want + "-a with report-api"}, spawned)
		})
	}
}

// TestTheWaitingReasonNamesWhichFixApplies pins ADR-0107 point 4's three
// cases, and that the third names every exclusion found.
func TestTheWaitingReasonNamesWhichFixApplies(t *testing.T) {
	for name, c := range map[string]struct {
		recipes []Recipe
		holdsHa bool
		want    string
	}{
		"no recipe carries the tags": {
			[]Recipe{{Name: "a", Tags: []string{"x"}, Account: "sub"}}, true,
			"no recipe carries every one of its tags",
		},
		"a matching recipe has no headroom": {
			[]Recipe{{Name: "a", Tags: []string{"x"}, Account: "sub"}, {Name: "b", Tags: []string{"r", "ha"}, Account: "spent"}}, true,
			"a recipe that carries its tags has no budget headroom",
		},
		"the matching recipes are all excluded": {
			[]Recipe{{Name: "a", Tags: []string{"r", "ha"}, Account: "sub"}, {Name: "b", Tags: []string{"r"}, Account: "sub"}}, false,
			"every recipe that carries its tags is excluded: its owner does not hold every tag of any of them; none reaches the attached tool search__query",
		},
	} {
		t.Run(name, func(t *testing.T) {
			g := grants{"agent:boss": {tagGrant("agent:boss", "r")}, "operator": {tagGrant("operator", "r")}}
			if c.holdsHa {
				g["agent:boss"] = append(g["agent:boss"], tagGrant("agent:boss", "ha"))
			}
			o := &fakeOneOffs{recipes: c.recipes}
			d, s := oneOffDispatcher(t, g, &fakeFleet{}, headroomOf{"sub": true}, o)
			d.Tools = toolReach{"search__query": {"#ha"}}
			n := newTask("r")
			n.Attachments.Tools = []string{"search__query"}
			tk, err := s.Create(context.Background(), access.Agent("boss"), n)
			require.NoError(t, err)
			d.Pass(context.Background())
			got := get(t, s, tk.ID)
			assert.Equal(t, Open, got.Status)
			assert.True(t, strings.HasSuffix(got.Log[len(got.Log)-1].Text, "; "+c.want), got.Log[len(got.Log)-1].Text)
			spawned, _ := o.snapshot()
			assert.Empty(t, spawned)
		})
	}
}

// An owner can lose a grant while the terminal starts. The first brief
// must wait for the same checks as a running one-off (ADRs 0060 and 0068).
func TestOneOffAuthorizationAtHandoff(t *testing.T) {
	for _, tc := range []struct {
		name  string
		owner access.Subject
		lost  string
	}{
		{"task tag", access.Agent("boss"), "work"},
		{"recipe tag", access.Agent("boss"), "extra"},
		{"still authorized", access.Agent("boss"), ""},
		{"operator", access.Operator, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			owner, lost := tc.owner, tc.lost
			g := grants{"operator": {tagGrant("operator", "work")}, "agent:boss": {tagGrant("agent:boss", "work"), tagGrant("agent:boss", "extra")}}
			fleet := &fakeFleet{}
			o := &fakeOneOffs{recipes: []Recipe{{Name: "writer", Tags: []string{"work", "extra"}, Account: "sub"}}, block: make(chan struct{})}
			d, s := oneOffDispatcher(t, g, fleet, headroomOf{"sub": true}, o)
			s.Carries = func(agent string) []string {
				if agent == "boss" {
					return []string{"work", "extra"}
				}
				return nil
			}
			n := &notices{}
			s.Notify = n.notify
			var warnings []string
			d.Warn = func(text string) { warnings = append(warnings, text) }
			tk := create(t, s, owner, "work")
			d.Pass(ctx)
			require.True(t, d.inFlight(d.spawning, tk.ID))
			switch lost {
			case "work":
				g[owner.String()] = g[owner.String()][1:]
			case "extra":
				g[owner.String()] = g[owner.String()][:1]
			}
			close(o.block)
			d.Wait()
			got := get(t, s, tk.ID)
			if lost == "" {
				require.Equal(t, Assigned, got.Status)
				require.Len(t, fleet.sent("writer-a"), 1)
				require.Equal(t, []string{owner.String()}, fleet.ownersOf("writer-a"))
				require.Empty(t, warnings)
				return
			}
			require.Empty(t, fleet.sent("writer-a"))
			require.Equal(t, Paused, got.Status)
			require.Len(t, warnings, 1)
			require.Len(t, n.all(), 1)
			require.Contains(t, n.all()[0], "agent:boss: Task "+tk.ID+" (Weekly report) is paused")
			require.Contains(t, warnings[0], `no longer holds tag "`+lost+`"`)
			_, ok := s.RunOf("writer-a")
			require.False(t, ok)
			d.Pass(ctx)
			d.Wait()
			got = get(t, s, tk.ID)
			require.True(t, got.Removed)
			require.Contains(t, last(got).Text, "harvest h-1")
			spawned, killed := o.snapshot()
			require.Len(t, spawned, 1)
			require.Equal(t, []string{"agent:boss writer-a"}, killed)
		})
	}
}

func TestOneOffOnlyInheritsItsLaunchersOwnerTag(t *testing.T) {
	g := grants{"agent:boss": {tagGrant("agent:boss", "work")}}
	d, s := dispatcher(t, g, &fakeFleet{}, headroomOf{})
	s.Carries = func(string) []string { return []string{"work", "alice", "bob"} }
	d.UserOf = func(name string) string {
		if name == "boss" {
			return "alice"
		}
		return "bob"
	}
	job := Task{Owner: "agent:boss", Assignee: "worker", Tags: []string{"work"}}
	tag, missing := d.unheldOneOff(job, []string{"work", "bob"})
	require.True(t, missing)
	require.Equal(t, "bob", tag)
	d.UserOf = func(string) string { return "alice" }
	job.Tags = append(job.Tags, "alice")
	tag, missing = d.unheldOneOff(job, []string{"work", "alice"})
	require.True(t, missing, "an explicit task tag still needs a route grant")
	require.Equal(t, "alice", tag)
}

func TestInvalidOneOffOwnerPausesWithReason(t *testing.T) {
	d, s := dispatcher(t, opGrants("work"), &fakeFleet{}, headroomOf{})
	job := create(t, s, access.Operator, "work")
	job.Owner = "malformed"
	job.Status, job.Assignee, job.OneOff = Assigned, "worker", true
	require.NoError(t, s.Store.Put(FolderOpen, job))
	s.Carries = func(string) []string { return []string{"work"} }
	var warning string
	d.Warn = func(text string) { warning = text }
	d.Pass(t.Context())
	got := get(t, s, job.ID)
	require.Equal(t, Paused, got.Status)
	require.Contains(t, last(got).Text, "not a valid subject")
	require.Contains(t, warning, "not a valid subject")
	require.NotContains(t, warning, `tag ""`)
}

func TestAHeldResourceNeverFailsATaskAndIsRetriedEveryPass(t *testing.T) {
	fleet := &fakeFleet{}
	held := fmt.Errorf("%w: folder /srv/data is held read-write by agent %q", core.ErrUnavailable, "other")
	o := &fakeOneOffs{recipes: []Recipe{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}, spawnErr: held}
	c := &countingOneOffs{fakeOneOffs: o}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	d.OneOffs = c
	s.Now = func() time.Time { return at.Add(time.Minute) }
	tk := create(t, s, access.Operator, "r")

	// Far more tries than MaxAttempts, one per pass and no wait between them:
	// the task is never failed nor counted.
	for n := 1; n <= MaxAttempts+4; n++ {
		passUntil(t, d, func() bool { return c.count() >= n })
		got := get(t, s, tk.ID)
		assert.Equal(t, Open, got.Status)
		assert.Zero(t, got.Attempts)
	}

	o.mu.Lock()
	o.spawnErr = nil
	o.mu.Unlock()
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })
	assert.Equal(t, Assigned, get(t, s, tk.ID).Status, "dispatched on the first pass after the folder is free")
}

func TestAnOlderTaskIsRetriedBeforeAYoungerOneEveryPass(t *testing.T) {
	fleet := &fakeFleet{}
	held := fmt.Errorf("%w: folder held", core.ErrUnavailable)
	o := &fakeOneOffs{recipes: []Recipe{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}, spawnErr: held}
	c := &countingOneOffs{fakeOneOffs: o}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	d.OneOffs = c
	var clockMu sync.Mutex
	clock := at.Add(time.Minute)
	s.Now = func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return clock }
	older := create(t, s, access.Operator, "r")
	passUntil(t, d, func() bool { return c.count() >= 1 })
	clockMu.Lock()
	clock = clock.Add(time.Second)
	clockMu.Unlock()
	younger := create(t, s, access.Operator, "r")
	passUntil(t, d, func() bool { return c.count() >= 4 })
	assert.Empty(t, get(t, s, younger.ID).Assignee)
	// Let the starts under way end: no pass runs while they do.
	require.Eventually(t, func() bool {
		return !d.inFlight(d.spawning, older.ID) && !d.inFlight(d.spawning, younger.ID)
	}, 5*time.Second, 5*time.Millisecond)

	// The folder frees: the oldest waiter claims it on the next pass.
	o.mu.Lock()
	o.spawnErr = nil
	o.mu.Unlock()
	passUntil(t, d, func() bool { return get(t, s, older.ID).Assignee != "" })
	assert.Equal(t, "writer-a", get(t, s, older.ID).Assignee, "the older task took the first claim")
}

func TestAGenuineSpawnErrorStillCountsAsAnAttempt(t *testing.T) {
	fleet := &fakeFleet{}
	o := &fakeOneOffs{recipes: []Recipe{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}, spawnErr: errors.New("boom")}
	c := &countingOneOffs{fakeOneOffs: o}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	d.OneOffs = c
	tk := create(t, s, access.Operator, "r")
	passUntil(t, d, func() bool { return c.count() == 1 && !d.inFlight(d.spawning, tk.ID) })
	assert.Equal(t, 1, get(t, s, tk.ID).Attempts, "a genuine failure counts")
}

// TestARefusedStartDoesNotWakeTheRunLoop pins that a start refused because a
// resource is held does not kick the loop: with a long interval and no other
// kick, the task is tried once, not over and over (#864).
func TestARefusedStartDoesNotWakeTheRunLoop(t *testing.T) {
	fleet := &fakeFleet{}
	held := fmt.Errorf("%w: folder held", core.ErrUnavailable)
	o := &fakeOneOffs{recipes: []Recipe{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}, spawnErr: held}
	c := &countingOneOffs{fakeOneOffs: o}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	d.OneOffs = c
	create(t, s, access.Operator, "r")

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); d.Run(ctx, time.Hour) }()
	require.Eventually(t, func() bool { return c.count() >= 1 }, 5*time.Second, 5*time.Millisecond)
	time.Sleep(300 * time.Millisecond)
	// One try from the first pass, and at most one more from the create's
	// own kick; never a spin.
	assert.LessOrEqual(t, c.count(), 2)

	// An external kick still brings a retry.
	before := c.count()
	d.Kick()
	require.Eventually(t, func() bool { return c.count() > before }, 5*time.Second, 5*time.Millisecond)
	cancel()
	<-done
}

// orderedOneOffs records the order spawns begin and holds the first until
// released, standing in for two recipes that claim the same exclusive folder.
type orderedOneOffs struct {
	*fakeOneOffs
	mu      sync.Mutex
	began   []string
	release chan struct{}
}

func (o *orderedOneOffs) Spawn(ctx context.Context, owner access.Subject, recipe, secret, checkout, channel string, tags []string) (core.Profile, error) {
	o.mu.Lock()
	o.began = append(o.began, recipe)
	first := len(o.began) == 1
	o.mu.Unlock()
	if first {
		<-o.release
	}
	return o.fakeOneOffs.Spawn(ctx, owner, recipe, secret, checkout, channel, tags)
}

func (o *orderedOneOffs) order() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.began)
}

func TestTwoRecipesSharingAFolderClaimItInTheOrderOfTheirTasks(t *testing.T) {
	fleet := &fakeFleet{}
	base := &fakeOneOffs{recipes: []Recipe{
		{Name: "alpha", Tags: []string{"ra"}, Account: "sub"},
		{Name: "beta", Tags: []string{"rb"}, Account: "sub"},
	}}
	o := &orderedOneOffs{fakeOneOffs: base, release: make(chan struct{})}
	d, s := oneOffDispatcher(t, opGrants("ra", "rb"), fleet, headroomOf{"sub": true}, base)
	d.OneOffs = o
	var clockMu sync.Mutex
	clock := at.Add(time.Minute)
	s.Now = func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return clock }
	older := create(t, s, access.Operator, "ra")
	clockMu.Lock()
	clock = clock.Add(time.Second)
	clockMu.Unlock()
	younger := create(t, s, access.Operator, "rb")

	passUntil(t, d, func() bool { return len(o.order()) >= 1 })
	// The younger task's start, of another recipe, does not begin while the
	// older one's is under way: they would race for the same folder.
	for range 5 {
		d.Pass(context.Background())
		time.Sleep(20 * time.Millisecond)
	}
	assert.Equal(t, []string{"alpha"}, o.order())

	close(o.release)
	passUntil(t, d, func() bool { return get(t, s, older.ID).Assignee != "" && get(t, s, younger.ID).Assignee != "" })
	assert.Equal(t, []string{"alpha", "beta"}, o.order())
}

func TestACanceledTaskWaitingItsTurnIsNeverStarted(t *testing.T) {
	fleet := &fakeFleet{}
	base := &fakeOneOffs{recipes: []Recipe{
		{Name: "alpha", Tags: []string{"ra"}, Account: "sub"},
		{Name: "beta", Tags: []string{"rb"}, Account: "sub"},
	}}
	o := &orderedOneOffs{fakeOneOffs: base, release: make(chan struct{})}
	d, s := oneOffDispatcher(t, opGrants("ra", "rb"), fleet, headroomOf{"sub": true}, base)
	d.OneOffs = o
	var clockMu sync.Mutex
	clock := at.Add(time.Minute)
	s.Now = func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return clock }
	older := create(t, s, access.Operator, "ra")
	clockMu.Lock()
	clock = clock.Add(time.Second)
	clockMu.Unlock()
	younger := create(t, s, access.Operator, "rb")

	passUntil(t, d, func() bool { return len(o.order()) >= 1 })
	d.Pass(context.Background())
	_, err := s.Cancel(context.Background(), access.Operator, younger.ID, "")
	require.NoError(t, err)
	close(o.release)
	passUntil(t, d, func() bool { return get(t, s, older.ID).Assignee != "" })
	time.Sleep(100 * time.Millisecond)
	assert.Equal(t, []string{"alpha"}, o.order(), "the canceled task's start never began")
	assert.False(t, d.inFlight(d.spawning, younger.ID))
}

func TestAnIndependentStartDoesNotWaitForAHeldOne(t *testing.T) {
	fleet := &fakeFleet{}
	base := &fakeOneOffs{recipes: []Recipe{
		{Name: "alpha", Tags: []string{"ra"}, Account: "sub"},
		{Name: "beta", Tags: []string{"rb"}, Account: "sub"},
	}}
	o := &orderedOneOffs{fakeOneOffs: base, release: make(chan struct{})}
	d, s := oneOffDispatcher(t, opGrants("ra", "rb"), fleet, headroomOf{"sub": true}, base)
	d.OneOffs = o
	// No folder is shared between the two recipes.
	d.FolderClash = func(held, wants []string) (string, bool) { return "", false }
	var clockMu sync.Mutex
	clock := at.Add(time.Minute)
	s.Now = func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return clock }
	create(t, s, access.Operator, "ra")
	clockMu.Lock()
	clock = clock.Add(time.Second)
	clockMu.Unlock()
	create(t, s, access.Operator, "rb")

	// The first start is held open; the second begins all the same.
	passUntil(t, d, func() bool { return len(o.order()) >= 2 })
	assert.ElementsMatch(t, []string{"alpha", "beta"}, o.order())
	close(o.release)
}

func TestTaskOutputChannelRequiresDedicatedWorker(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Name: "shared", Tags: []string{"r"}, Account: "sub", Running: true}}}
	o := &fakeOneOffs{recipes: []Recipe{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	n := newTask("r")
	n.OutputChannel = "updates"
	s.CheckOutput = func(ch string) error {
		if ch != "updates" {
			return errors.New("unknown channel")
		}
		return nil
	}
	_, err := s.Create(t.Context(), access.Agent("shared"), n)
	require.ErrorIs(t, err, ErrDenied)
	invalid := n
	invalid.OutputChannel = "unknown"
	_, err = s.Create(t.Context(), access.Operator, invalid)
	require.ErrorIs(t, err, ErrBadRequest)
	job, err := s.Create(t.Context(), access.Operator, n)
	require.NoError(t, err)
	require.Equal(t, "updates", get(t, s, job.ID).OutputChannel)
	passUntil(t, d, func() bool { return get(t, s, job.ID).Assignee == "writer-a" })
	spawned, _ := o.snapshot()
	require.Equal(t, []string{"operator writer -> writer-a on updates"}, spawned)
	require.Empty(t, fleet.sent("shared"))
}

func TestMountWaitIgnoresFreshWorkerNames(t *testing.T) {
	o := &fakeOneOffs{recipes: []Recipe{{Name: "writer", Tags: []string{"r"}, Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r"), &fakeFleet{}, headroomOf{"sub": true}, o)
	job := create(t, s, access.Operator, "r")
	start := len(job.Log)
	for i, block := range []core.MountHeld{
		{Folder: "/data", Holder: "first"},
		{Folder: "/data", Holder: "second"},
		{Folder: "/other", Holder: "second"},
	} {
		for n := range 5 {
			o.spawnErr = fmt.Errorf("start writer-%d: %w, agent writer-%d waits until it lets go", n, &block, n)
			d.Pass(t.Context())
			d.Wait()
		}
		got := get(t, s, job.ID)
		require.Len(t, got.Log, start+i+1)
		require.Contains(t, last(got).Text, block.Error())
		require.NotContains(t, last(got).Text, "writer-")
		require.Zero(t, got.Attempts)
	}
	o.spawnErr = nil
	d.Pass(t.Context())
	d.Wait()
	got := get(t, s, job.ID)
	require.Equal(t, Assigned, got.Status)
	require.Len(t, got.Log, start+4)
}
