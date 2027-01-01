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
	profiles  []Profile
	spawned   []string // "owner profile -> name"
	killed    []string // "owner name"
	spawnErr  error
	exclusive bool
	killErr   error
	gone      bool
	forgot    []string
	retained  []string
	reason    string
	keepErr   error // why the copy of a transcript failed
	forgetErr error
	block     chan struct{}
	n         int
	tags      map[string][]string // name -> the tags it was started with beside its profile's
}

func (f *fakeOneOffs) LaunchProfiles() []Profile { return f.profiles }
func (f *fakeOneOffs) Spawn(_ context.Context, owner access.Subject, profile, secret, checkout, channel string, tags []string, starting func(string)) (core.Profile, error) {
	if f.block != nil {
		<-f.block
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.exclusive && len(f.spawned) > len(f.killed) {
		return core.Profile{}, &core.MountHeld{Folder: "/data", Holder: f.spawned[len(f.spawned)-1]}
	}
	if f.spawnErr != nil {
		return core.Profile{}, f.spawnErr
	}
	f.n++
	name := profile + "-" + string(rune('a'+f.n-1))
	entry := owner.String() + " " + profile + " -> " + name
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
func (f *fakeOneOffs) Kill(_ context.Context, owner access.Subject, agent, transcript string) (OneOffResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if transcript != "" {
		f.retained = append(f.retained, transcript)
	}
	if f.killErr != nil {
		return OneOffResult{}, f.killErr
	}
	f.killed = append(f.killed, owner.String()+" "+agent)
	return OneOffResult{Harvest: "h-1", Gone: f.gone, TranscriptErr: f.keepErr, WorkdirReason: f.reason}, nil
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
	// A visible assignment can precede the last store write of another start.
	t.Cleanup(d.Wait)
	return d, s
}

// Release blocked starts before cleanup waits for them, even on a fatal assertion.
func releaseOnCleanup(t *testing.T, gate chan struct{}) func() {
	t.Helper()
	release := sync.OnceFunc(func() { close(gate) })
	t.Cleanup(release)
	return release
}

// passUntil runs passes until cond holds: a spawn or a kill runs beside the pass.
func passUntil(t *testing.T, d *Dispatcher, cond func() bool) {
	t.Helper()
	// Eventually can leave its callback running on timeout. Keep Pass on the
	// test goroutine so cleanup cannot race a new start.
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case <-timeout:
			t.Fatal("dispatch condition still false after 5s")
		case <-tick.C:
			d.Pass(t.Context())
			if cond() {
				return
			}
		}
	}
}

func TestWithNoAgentFreeAOneOffIsSpawnedForTheOwnerAndAssigned(t *testing.T) {
	fleet := &fakeFleet{}
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	tk := create(t, s, access.Operator, "r")
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })

	got := get(t, s, tk.ID)
	assert.Equal(t, "writer-a", got.Assignee)
	assert.True(t, got.OneOff)
	assert.Equal(t, Assigned, got.Status)
	assert.Equal(t, "assigned to writer-a, a one-off from profile writer", got.Log[len(got.Log)-1].Text)
	spawned, _ := o.snapshot()
	assert.Equal(t, []string{"operator writer -> writer-a"}, spawned, "spawned with the owner as requester")
	require.Eventually(t, func() bool { return len(fleet.sent("writer-a")) == 1 }, 5*time.Second, 10*time.Millisecond, "the brief is delivered just after the assignment is written")
	assert.Contains(t, fleet.sent("writer-a")[0], "You are assigned task "+tk.ID)
	assert.Equal(t, []string{"operator"}, fleet.ownersOf("writer-a"), "the brief is for the task's owner")
}

func TestAnExistingAgentIsPreferredToAOneOff(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "bee", Tags: []string{"r"}, Account: "sub"}}}
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	tk := create(t, s, access.Operator, "r")
	d.Pass(context.Background())
	assert.Equal(t, "bee", get(t, s, tk.ID).Assignee)
	spawned, _ := o.snapshot()
	assert.Empty(t, spawned)
}

func createOn(t *testing.T, s *Service, profile string, tags ...string) Task {
	t.Helper()
	n := newTask(tags...)
	n.Profile = profile
	tk, err := s.Create(t.Context(), access.Operator, n)
	require.NoError(t, err)
	return tk
}

func TestOnlyTheNamedProfileCanStartAOneOff(t *testing.T) {
	for _, name := range []string{"missing", "spent", "writer"} {
		t.Run(name, func(t *testing.T) {
			fleet := &fakeFleet{}
			o := &fakeOneOffs{profiles: []Profile{{Name: "other", Account: "sub"}, {Name: "spent", Account: "spent"}, {Name: "writer", Account: "sub"}}}
			d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
			tk := createOn(t, s, name, "r")
			if name == "writer" {
				passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })
				assert.Equal(t, "writer-a", get(t, s, tk.ID).Assignee)
				assert.Equal(t, []string{"r"}, o.tags["writer-a"])
			} else {
				d.Pass(t.Context())
				d.inflight.Wait()
				assert.Equal(t, Open, get(t, s, tk.ID).Status)
				assert.Contains(t, last(get(t, s, tk.ID)).Text, "selected profile")
				spawned, _ := o.snapshot()
				assert.Empty(t, spawned)
			}
		})
	}
}

// A running agent is matched by its tags alone (#914): the profile it was
// launched from does not decide whether it may take a task.
func TestARunningAgentIsMatchedByTagsNotByProfile(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Name: "other-a", Profile: "other", Tags: []string{"r"}, Running: true, Account: "sub"}}}
	o := &fakeOneOffs{profiles: []Profile{{Name: "other", Account: "sub"}, {Name: "writer", Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	tk := createOn(t, s, "writer", "r")
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })
	assert.Equal(t, "other-a", get(t, s, tk.ID).Assignee)
	spawned, _ := o.snapshot()
	assert.Empty(t, spawned, "no one-off is started when a running agent carries the tags")
}

// A task that wants agents of one profile asks for the tag a launch from it
// carries, which is the profile's name.
func TestATaskSelectsAProfilesAgentsByItsNameTag(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{
		{Name: "other-a", Profile: "other", Tags: []string{"r", "other"}, Running: true, Account: "sub"},
		{Name: "writer-b", Profile: "writer", Tags: []string{"r", "writer"}, Running: true, Account: "sub"},
	}}
	o := &fakeOneOffs{profiles: []Profile{{Name: "other", Account: "sub"}, {Name: "writer", Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r", "writer"), fleet, headroomOf{"sub": true}, o)
	tk := createOn(t, s, "writer", "r", "writer")
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })
	assert.Equal(t, "writer-b", get(t, s, tk.ID).Assignee)
}

func TestAFailedSpawnIsNotedAndTheTaskStaysOpen(t *testing.T) {
	fleet := &fakeFleet{}
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}, spawnErr: errors.New("request denied: operator said no")}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	tk := create(t, s, access.Operator, "r")
	passUntil(t, d, func() bool {
		l := get(t, s, tk.ID).Log
		return len(l) > 0 && l[len(l)-1].By == Pao
	})
	got := get(t, s, tk.ID)
	assert.Equal(t, Open, got.Status)
	assert.Equal(t, "waiting: a one-off from profile writer could not be started: request denied: operator said no (attempt 1 of 3)", got.Log[len(got.Log)-1].Text)
}

func TestOneSpawnAtATimePerTask(t *testing.T) {
	fleet := &fakeFleet{}
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}, block: make(chan struct{})}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	release := releaseOnCleanup(t, o.block)
	tk := create(t, s, access.Operator, "r")
	for range 5 {
		d.Pass(context.Background())
	}
	release()
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })
	spawned, _ := o.snapshot()
	assert.Len(t, spawned, 1, "passes while a spawn is under way start no other")
}

func TestAOneOffWhoseTaskWentElsewhereIsKilled(t *testing.T) {
	fleet := &fakeFleet{}
	base := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}}
	o := &orderedOneOffs{fakeOneOffs: base, release: make(chan struct{})}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, base)
	release := releaseOnCleanup(t, o.release)
	d.OneOffs = o
	tk := create(t, s, access.Operator, "r")
	d.Pass(context.Background())
	require.Eventually(t, func() bool { return len(o.order()) == 1 }, 5*time.Second, 5*time.Millisecond)
	_, err := s.Cancel(context.Background(), access.Operator, tk.ID, "")
	require.NoError(t, err)
	release()
	require.Eventually(t, func() bool { _, k := o.snapshot(); return len(k) == 1 }, 5*time.Second, 10*time.Millisecond)
	_, killed := o.snapshot()
	assert.Equal(t, []string{"operator writer-a"}, killed)
	assert.Empty(t, get(t, s, tk.ID).Assignee)
}

func TestAOneOffThatCannotBeToldIsKilledAndTheTaskOpenAgain(t *testing.T) {
	fleet := &fakeFleet{fail: map[string]error{"writer-a": errors.New("not ready")}}
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}}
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
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}, keepErr: errors.New("no such file")}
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

func TestAOneOffReportsWorkdirRemovalFailure(t *testing.T) {
	fleet := &fakeFleet{}
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}, reason: "removal failed"}
	g := opGrants("r")
	g["agent:boss"] = []access.Grant{tagGrant("agent:boss", "r")}
	d, s := oneOffDispatcher(t, g, fleet, headroomOf{"sub": true}, o)
	tk := create(t, s, access.Agent("boss"), "r")
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })
	_, err := s.Report(context.Background(), access.Agent("writer-a"), tk.ID, Report{Status: Done})
	require.NoError(t, err)
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Removed })
	got := get(t, s, tk.ID)
	assert.Equal(t, "one-off writer-a ended; its outputs are in harvest h-1; its workdir was kept because removal failed; its transcript is kept with it for audit", got.Log[len(got.Log)-1].Text)
}

func TestAOneOffIsKilledWhenItsTaskIsOverAndTheHarvestNoted(t *testing.T) {
	for _, end := range []string{"done", "canceled"} {
		fleet := &fakeFleet{}
		o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}}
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

func TestAnOperatorLaunchedAssigneeIsNeverKilled(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "bee", Tags: []string{"r"}, Account: "sub"}}}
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
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}}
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
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}}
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
	fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "bee", Tags: []string{"r"}, Account: "sub"}}}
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
	fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "bee", Tags: []string{"r"}, Account: "sub"}}}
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
	fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "bee", Tags: []string{"r"}, Account: "sub"}}}
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	running := create(t, s, access.Operator, "r")
	d.Pass(context.Background())
	require.Equal(t, "bee", get(t, s, running.ID).Assignee)
	// An operator-launched agent's finished task, and a one-off's task still running.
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
	fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "bee", Tags: []string{"r"}, Account: "sub"}}}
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
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}, block: make(chan struct{})}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	release := releaseOnCleanup(t, o.block)
	tk := create(t, s, access.Operator, "r")
	d.Pass(context.Background())
	// An agent frees up while the one-off is starting: the task is the one-off's.
	fleet.mu.Lock()
	fleet.candidates = []Candidate{{Profile: "writer", Name: "bee", Tags: []string{"r"}, Account: "sub"}}
	fleet.mu.Unlock()
	d.Pass(context.Background())
	assert.Empty(t, get(t, s, tk.ID).Assignee)
	release()
	passUntil(t, d, func() bool { return get(t, s, tk.ID).Assignee != "" })
	assert.Equal(t, "writer-a", get(t, s, tk.ID).Assignee)
}

func TestAFailedSpawnIsNotTriedAgainBeforeTheWaitIsOver(t *testing.T) {
	fleet := &fakeFleet{}
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}, spawnErr: errors.New("request denied")}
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

func (c *countingOneOffs) Spawn(ctx context.Context, owner access.Subject, profile, secret, checkout, channel string, tags []string, starting func(string)) (core.Profile, error) {
	c.mu.Lock()
	c.spawns++
	gate := c.gate
	c.mu.Unlock()
	if gate != nil {
		<-gate
	}
	return c.fakeOneOffs.Spawn(ctx, owner, profile, secret, checkout, channel, tags, starting)
}

func (c *countingOneOffs) count() int { c.mu.Lock(); defer c.mu.Unlock(); return c.spawns }

func TestSecretReachUsesOnlyRequestedTags(t *testing.T) {
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r", "vault"), &fakeFleet{}, headroomOf{"sub": true}, o)
	s.SecretTags = func(string) []string { return []string{"vault"} }
	tk := Task{Profile: "writer", Owner: "operator", Tags: []string{"r"}, Attachments: Attachments{Secret: "key"}}
	_, why, _ := d.selectedProfile(tk)
	assert.Contains(t, why, "secret")
	tk.Tags = append(tk.Tags, "vault")
	name, _, _ := d.selectedProfile(tk)
	assert.Equal(t, "writer", name)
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
		{"profile tag", access.Agent("boss"), "extra"},
		{"still authorized", access.Agent("boss"), ""},
		{"operator", access.Operator, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			owner, lost := tc.owner, tc.lost
			g := grants{"operator": {tagGrant("operator", "work")}, "agent:boss": {tagGrant("agent:boss", "work"), tagGrant("agent:boss", "extra")}}
			fleet := &fakeFleet{}
			o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}, block: make(chan struct{})}
			d, s := oneOffDispatcher(t, g, fleet, headroomOf{"sub": true}, o)
			release := releaseOnCleanup(t, o.block)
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
			tk := create(t, s, owner, "work", "extra")
			d.Pass(ctx)
			require.True(t, d.inFlight(d.spawning, tk.ID))
			switch lost {
			case "work":
				g[owner.String()] = g[owner.String()][1:]
			case "extra":
				g[owner.String()] = g[owner.String()][:1]
			}
			release()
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
	job.Grantor = "" // legacy record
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
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}, spawnErr: held}
	c := &countingOneOffs{fakeOneOffs: o}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	d.OneOffs = c
	s.Now = func() time.Time { return at.Add(time.Minute) }
	tk := create(t, s, access.Operator, "r")

	// Far more tries than d.MaxAttempts, one per pass and no wait between them:
	// the task is never failed nor counted.
	for n := 1; n <= d.MaxAttempts+4; n++ {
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
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}, spawnErr: held}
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
	d.Wait()

	// The folder frees: the oldest waiter claims it on the next pass.
	o.mu.Lock()
	o.spawnErr = nil
	o.mu.Unlock()
	passUntil(t, d, func() bool { return get(t, s, older.ID).Assignee != "" })
	assert.Equal(t, "writer-a", get(t, s, older.ID).Assignee, "the older task took the first claim")
}

func TestAGenuineSpawnErrorStillCountsAsAnAttempt(t *testing.T) {
	fleet := &fakeFleet{}
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}, spawnErr: errors.New("boom")}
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
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}, spawnErr: held}
	c := &countingOneOffs{fakeOneOffs: o}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	d.OneOffs = c
	create(t, s, access.Operator, "r")

	d.Start(t.Context(), time.Hour)
	require.Eventually(t, func() bool { return c.count() >= 1 }, 5*time.Second, 5*time.Millisecond)
	time.Sleep(300 * time.Millisecond)
	// One try from the first pass, and at most one more from the create's
	// own kick; never a spin.
	assert.LessOrEqual(t, c.count(), 2)

	// An external kick still brings a retry.
	before := c.count()
	d.Kick()
	require.Eventually(t, func() bool { return c.count() > before }, 5*time.Second, 5*time.Millisecond)
}

// orderedOneOffs records the order spawns begin and holds the first until
// released, standing in for two profiles that claim the same exclusive folder.
type orderedOneOffs struct {
	*fakeOneOffs
	mu      sync.Mutex
	began   []string
	release chan struct{}
}

func (o *orderedOneOffs) Spawn(ctx context.Context, owner access.Subject, profile, secret, checkout, channel string, tags []string, starting func(string)) (core.Profile, error) {
	o.mu.Lock()
	o.began = append(o.began, profile)
	first := len(o.began) == 1
	o.mu.Unlock()
	if first {
		<-o.release
	}
	return o.fakeOneOffs.Spawn(ctx, owner, profile, secret, checkout, channel, tags, starting)
}

func (o *orderedOneOffs) order() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.began)
}

func TestTwoLaunchProfilesSharingAFolderClaimItInTheOrderOfTheirTasks(t *testing.T) {
	fleet := &fakeFleet{}
	base := &fakeOneOffs{profiles: []Profile{
		{Name: "alpha", Account: "sub"},
		{Name: "beta", Account: "sub"},
	}}
	o := &orderedOneOffs{fakeOneOffs: base, release: make(chan struct{})}
	d, s := oneOffDispatcher(t, opGrants("ra", "rb"), fleet, headroomOf{"sub": true}, base)
	release := releaseOnCleanup(t, o.release)
	d.OneOffs = o
	var clockMu sync.Mutex
	clock := at.Add(time.Minute)
	s.Now = func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return clock }
	older := createOn(t, s, "alpha", "ra")
	clockMu.Lock()
	clock = clock.Add(time.Second)
	clockMu.Unlock()
	younger := createOn(t, s, "beta", "rb")

	passUntil(t, d, func() bool { return len(o.order()) >= 1 })
	// The younger task's start, of another profile, does not begin while the
	// older one's is under way: they would race for the same folder.
	for range 5 {
		d.Pass(context.Background())
		time.Sleep(20 * time.Millisecond)
	}
	assert.Equal(t, []string{"alpha"}, o.order())

	release()
	passUntil(t, d, func() bool { return get(t, s, older.ID).Assignee != "" && get(t, s, younger.ID).Assignee != "" })
	assert.Equal(t, []string{"alpha", "beta"}, o.order())
}

func TestACanceledTaskWaitingItsTurnIsNeverStarted(t *testing.T) {
	fleet := &fakeFleet{}
	base := &fakeOneOffs{profiles: []Profile{
		{Name: "alpha", Account: "sub"},
		{Name: "beta", Account: "sub"},
	}}
	o := &orderedOneOffs{fakeOneOffs: base, release: make(chan struct{})}
	d, s := oneOffDispatcher(t, opGrants("ra", "rb"), fleet, headroomOf{"sub": true}, base)
	release := releaseOnCleanup(t, o.release)
	d.OneOffs = o
	var clockMu sync.Mutex
	clock := at.Add(time.Minute)
	s.Now = func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return clock }
	older := createOn(t, s, "alpha", "ra")
	clockMu.Lock()
	clock = clock.Add(time.Second)
	clockMu.Unlock()
	younger := createOn(t, s, "beta", "rb")

	passUntil(t, d, func() bool { return len(o.order()) >= 1 })
	d.Pass(context.Background())
	_, err := s.Cancel(context.Background(), access.Operator, younger.ID, "")
	require.NoError(t, err)
	release()
	passUntil(t, d, func() bool { return get(t, s, older.ID).Assignee != "" })
	time.Sleep(100 * time.Millisecond)
	assert.Equal(t, []string{"alpha"}, o.order(), "the canceled task's start never began")
	assert.False(t, d.inFlight(d.spawning, younger.ID))
}

func TestAnIndependentStartDoesNotWaitForAHeldOne(t *testing.T) {
	fleet := &fakeFleet{}
	base := &fakeOneOffs{profiles: []Profile{
		{Name: "alpha", Account: "sub"},
		{Name: "beta", Account: "sub"},
	}}
	o := &orderedOneOffs{fakeOneOffs: base, release: make(chan struct{})}
	d, s := oneOffDispatcher(t, opGrants("ra", "rb"), fleet, headroomOf{"sub": true}, base)
	release := releaseOnCleanup(t, o.release)
	d.OneOffs = o
	// No folder is shared between the two profiles.
	d.FolderClash = func(held, wants []string) (string, bool) { return "", false }
	var clockMu sync.Mutex
	clock := at.Add(time.Minute)
	s.Now = func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return clock }
	createOn(t, s, "alpha", "ra")
	clockMu.Lock()
	clock = clock.Add(time.Second)
	clockMu.Unlock()
	createOn(t, s, "beta", "rb")

	// The first start is held open; the second begins all the same.
	passUntil(t, d, func() bool { return len(o.order()) >= 2 })
	assert.ElementsMatch(t, []string{"alpha", "beta"}, o.order())
	release()
	d.Wait()
}

func TestTaskOutputChannelRequiresDedicatedWorker(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "shared", Tags: []string{"r"}, Account: "sub", Running: true}}}
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}}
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
	o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}}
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

// registeredOneOffs keeps each one-off it starts in the fleet's candidates, as
// the registry does, until it is killed. While one is registered, the folder it
// holds read-write is held: a start for another task is refused. kill, when
// set, holds a kill before the one-off leaves the registry.
type registeredOneOffs struct {
	*fakeOneOffs
	fleet   *fakeFleet
	kill    chan struct{}
	killing chan struct{}
}

func (r *registeredOneOffs) Spawn(ctx context.Context, owner access.Subject, profile, secret, checkout, channel string, tags []string, starting func(string)) (core.Profile, error) {
	r.fleet.mu.Lock()
	defer r.fleet.mu.Unlock()
	if len(r.fleet.candidates) > 0 {
		return core.Profile{}, fmt.Errorf("%w: folder /srv/data is held read-write by agent %q", core.ErrUnavailable, r.fleet.candidates[0].Name)
	}
	p, err := r.fakeOneOffs.Spawn(ctx, owner, profile, secret, checkout, channel, tags, starting)
	if err == nil {
		r.fleet.candidates = append(r.fleet.candidates, Candidate{Profile: profile, Name: p.Name, Tags: p.Tags, Account: "sub", Running: true, OneOff: true})
	}
	return p, err
}

func (r *registeredOneOffs) Kill(ctx context.Context, owner access.Subject, agent, transcript string) (OneOffResult, error) {
	close(r.killing)
	<-r.kill
	r.fleet.mu.Lock()
	r.fleet.candidates = slices.DeleteFunc(r.fleet.candidates, func(c Candidate) bool { return c.Name == agent })
	r.fleet.mu.Unlock()
	return r.fakeOneOffs.Kill(ctx, owner, agent, transcript)
}

// TestAWaitingTaskGoesToAFreshOneOffNotTheOneBeingRemoved pins #1071: two
// tasks need the same read-write folder. When the first one-off finishes, it
// stays registered while it is removed, but it is never a candidate for the
// second task, which goes straight to a new one-off.
func TestAWaitingTaskGoesToAFreshOneOffNotTheOneBeingRemoved(t *testing.T) {
	fleet := &fakeFleet{}
	r := &registeredOneOffs{fakeOneOffs: &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}}, fleet: fleet, kill: make(chan struct{}), killing: make(chan struct{})}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, r.fakeOneOffs)
	d.OneOffs = r
	release := releaseOnCleanup(t, r.kill)

	first := create(t, s, access.Operator, "r")
	passUntil(t, d, func() bool { return get(t, s, first.ID).Assignee != "" })
	require.Equal(t, "writer-a", get(t, s, first.ID).Assignee)
	second := create(t, s, access.Operator, "r")
	passUntil(t, d, func() bool {
		return slices.ContainsFunc(get(t, s, second.ID).Log, func(e LogEntry) bool { return strings.Contains(e.Text, "held read-write by agent") })
	})

	_, err := s.Report(t.Context(), access.Agent("writer-a"), first.ID, Report{Status: Done})
	require.NoError(t, err)
	// The first one-off is being removed and is still registered: passes in
	// this window must not hand it the second task.
	passUntil(t, d, func() bool {
		select {
		case <-r.killing:
			return true
		default:
			return false
		}
	})
	for range 3 {
		d.Pass(t.Context())
	}
	assert.Empty(t, get(t, s, second.ID).Assignee, "a one-off being removed is no candidate")

	release()
	passUntil(t, d, func() bool { return get(t, s, second.ID).Assignee != "" })
	got := get(t, s, second.ID)
	assert.Equal(t, "writer-b", got.Assignee)
	var assigned []string
	for _, e := range got.Log {
		assert.NotContains(t, e.Text, "writer-a could not be told", "no failed delivery to the removed one-off")
		if strings.HasPrefix(e.Text, "assigned to ") {
			assigned = append(assigned, e.Text)
		}
	}
	assert.Equal(t, []string{"assigned to writer-b, a one-off from profile writer"}, assigned, "one assignment, to the fresh one-off")
}

// startingOneOffs starts a one-off as the node does: it names the agent
// through starting, waits on gate, then registers it in the fleet as a
// one-off and returns. A start is refused while any one-off is registered or
// being started, as a read-write folder it holds would refuse it.
type startingOneOffs struct {
	*fakeOneOffs
	fleet *fakeFleet
	gate  chan struct{}
	mu    sync.Mutex
	busy  bool
}

func (o *startingOneOffs) Spawn(ctx context.Context, owner access.Subject, profile, secret, checkout, channel string, tags []string, starting func(string)) (core.Profile, error) {
	o.mu.Lock()
	o.fleet.mu.Lock()
	held := o.busy || len(o.fleet.candidates) > 0
	o.fleet.mu.Unlock()
	if held {
		o.mu.Unlock()
		return core.Profile{}, fmt.Errorf("%w: folder /srv/data is held read-write", core.ErrUnavailable)
	}
	o.busy = true
	o.mu.Unlock()
	starting(profile + "-a")
	<-o.gate
	p, err := o.fakeOneOffs.Spawn(ctx, owner, profile, secret, checkout, channel, tags, starting)
	if err == nil {
		o.fleet.mu.Lock()
		o.fleet.candidates = append(o.fleet.candidates, Candidate{Profile: profile, Name: p.Name, Tags: p.Tags, Account: "sub", Running: true, OneOff: true})
		o.fleet.mu.Unlock()
	}
	return p, err
}

// handoffFleet runs hook, once armed, as a pass reads the candidates: after
// the pass has read the tasks.
type handoffFleet struct {
	*fakeFleet
	hook func()
}

func (f *handoffFleet) Candidates() []Candidate {
	if h := f.hook; h != nil {
		f.hook = nil
		h()
	}
	return f.fakeFleet.Candidates()
}

// TestAOneOffThatFinishesStartingDuringAPassTakesNoOtherTask pins the handoff
// in #1071: a start ends after a pass read the tasks and before it read the
// candidates. The pass's snapshot shows the first task unassigned and the
// launch is over, but the fleet already lists the one-off. It must not take
// the second task.
func TestAOneOffThatFinishesStartingDuringAPassTakesNoOtherTask(t *testing.T) {
	inner := &fakeFleet{}
	fleet := &handoffFleet{fakeFleet: inner}
	o := &startingOneOffs{fakeOneOffs: &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}}, fleet: inner, gate: make(chan struct{})}
	d, s := dispatcher(t, opGrants("r"), inner, headroomOf{"sub": true})
	d.Fleet = fleet
	d.OneOffs = o
	t.Cleanup(d.Wait)
	release := releaseOnCleanup(t, o.gate)

	first := create(t, s, access.Operator, "r")
	d.Pass(t.Context())
	require.Eventually(t, func() bool { return d.launching("writer-a") }, 5*time.Second, time.Millisecond, "the one-off is named before it is registered")
	second := create(t, s, access.Operator, "r")

	fleet.hook = func() {
		release()
		require.Eventually(t, func() bool {
			return get(t, s, first.ID).Assignee == "writer-a" && !d.launching("writer-a")
		}, 5*time.Second, time.Millisecond)
	}
	d.Pass(t.Context())
	require.Nil(t, fleet.hook, "the pass read the candidates")
	d.Wait()

	assert.Equal(t, "writer-a", get(t, s, first.ID).Assignee)
	assert.NotEqual(t, "writer-a", get(t, s, second.ID).Assignee, "a one-off takes only the task it was started for")
	assert.Len(t, inner.sent("writer-a"), 1, "the one-off is told of its own task only")
}

// launching says the named one-off is being started: named, its task not yet
// assigned to it.
func (d *Dispatcher) launching(name string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, ok := d.launches[name]
	return ok
}

func TestBlockedOneOffReleasesFolderAndWaitsForAnswer(t *testing.T) {
	fleet := &fakeFleet{}
	o := &fakeOneOffs{exclusive: true, profiles: []Profile{{Name: "writer", Account: "sub"}}}
	d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
	a := newAnswering()
	d.Responsive = a
	first := create(t, s, access.Operator, "r")
	passUntil(t, d, func() bool { return len(fleet.sent("writer-a")) == 1 })
	second := create(t, s, access.Operator, "r")
	d.Pass(t.Context())
	d.Wait()
	require.Empty(t, get(t, s, second.ID).Assignee)
	_, err := s.Report(t.Context(), access.Agent("writer-a"), first.ID, Report{Status: Blocked, Comment: "Which bucket?", Log: "Prepared files"})
	require.NoError(t, err)
	a.stop("writer-a")
	passUntil(t, d, func() bool { return len(fleet.sent("writer-b")) == 1 })
	require.Equal(t, "writer-b", get(t, s, second.ID).Assignee)
	_, err = s.Report(t.Context(), access.Agent("writer-b"), second.ID, Report{Status: Done})
	require.NoError(t, err)
	for range 4 {
		d.Pass(t.Context())
		d.Wait()
	}
	spawned, killed := o.snapshot()
	require.Len(t, spawned, 2)
	require.Equal(t, []string{"operator writer-a", "operator writer-b"}, killed)
	waiting := get(t, s, first.ID)
	assert.Equal(t, Blocked, waiting.Status)
	assert.Empty(t, waiting.Assignee)
	assert.Zero(t, waiting.Attempts)
	_, err = s.Comment(t.Context(), access.Operator, first.ID, "Use staging")
	require.NoError(t, err)
	passUntil(t, d, func() bool { return len(fleet.sent("writer-c")) > 0 })
	d.Pass(t.Context())
	messages := fleet.sent("writer-c")
	require.Len(t, messages, 1)
	for _, text := range []string{"Which bucket?", "Use staging", "Prepared files"} {
		assert.Contains(t, messages[0], text)
	}
}

func TestAnswerDuringBlockedCleanup(t *testing.T) {
	for _, act := range []string{"resume", "retry", "edit"} {
		t.Run(act, func(t *testing.T) {
			fleet := &fakeFleet{}
			o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Account: "sub"}}}
			d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true}, o)
			item := create(t, s, access.Operator, "r")
			passUntil(t, d, func() bool { return len(fleet.sent("writer-a")) == 1 })
			ctx := t.Context()
			_, err := s.Report(ctx, access.Agent("writer-a"), item.ID, Report{Status: Blocked, Comment: "Which folder?"})
			require.NoError(t, err)
			var answered Task
			switch act {
			case "resume":
				answered, err = s.Resume(ctx, access.Operator, item.ID)
			case "retry":
				answered, err = s.Retry(ctx, access.Operator, item.ID)
			case "edit":
				how := "Use staging"
				answered, err = s.EditTask(ctx, access.Operator, item.ID, Edit{How: &how})
			}
			require.NoError(t, err)
			require.True(t, answered.Released)
			passUntil(t, d, func() bool { return len(fleet.sent("writer-b")) > 0 })
			assert.Contains(t, fleet.sent("writer-b")[0], "Which folder?")
			if act == "edit" {
				assert.Contains(t, fleet.sent("writer-b")[0], "Use staging")
			}
			_, killed := o.snapshot()
			assert.Equal(t, []string{"operator writer-a"}, killed)
		})
	}
}
