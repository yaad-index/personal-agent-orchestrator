package temp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/control"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/harvest"
	"github.com/yaad-index/personal-agent-orchestrator/internal/launch"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mirror"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/workdir"
)

const launchYAML = `description: reads and reports
backend: claude-code
startup:
  command: "run-agent --name {name}"
  ready_pattern: "READY>"
  ready_timeout: 30s
transcript:
  format: harness-jsonl
workdir:
  files:
    README.md: hello
tools: [Read]
`

// fakes ---------------------------------------------------------------

type events struct {
	mu  sync.Mutex
	log []string
}

func (e *events) add(s string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.log = append(e.log, s)
}

func (e *events) all() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.log...)
}

type fakePlane struct {
	ev   *events
	fail error
	// atKill runs when a kill arrives, before it returns.
	atKill func(core.Profile)
}

func (p *fakePlane) Kill(_ context.Context, prof core.Profile) error {
	p.ev.add("kill:" + prof.Name)
	if p.atKill != nil {
		p.atKill(prof)
	}
	return p.fail
}

type fakeStarter struct {
	ev   *events
	fail error
	got  []core.Profile
}

func (s *fakeStarter) Ensure(_ context.Context, p core.Profile) (bool, error) {
	s.ev.add("start:" + p.Name)
	s.got = append(s.got, p)
	return s.fail == nil, s.fail
}

type fakeChannels struct {
	ev    *events
	names []string
	bound map[string]string
}

func (c *fakeChannels) HasChannel(n string) bool {
	for _, x := range c.names {
		if x == n {
			return true
		}
	}
	return false
}
func (c *fakeChannels) Channels() []string { return c.names }
func (c *fakeChannels) Bind(a, ch string) error {
	c.ev.add("bind:" + a + ":" + ch)
	c.bound[a] = ch
	return nil
}
func (c *fakeChannels) Unbind(a string) {
	c.ev.add("unbind:" + a)
	delete(c.bound, a)
}

type fakeGate struct {
	allow bool
	got   []gate.Request
	// deny, when set, is the deny rules a human's launch is checked against
	deny func(tool string, input json.RawMessage) (string, bool)
}

func (g *fakeGate) Decide(_ context.Context, r gate.Request) gate.Decision {
	g.got = append(g.got, r)
	if g.allow {
		return gate.Decision{Allow: true, Via: "operator", Reason: "ok"}
	}
	return gate.Decision{Via: "operator", Reason: "no thanks"}
}

func (g *fakeGate) Denied(tool string, input json.RawMessage) (string, bool) {
	if g.deny == nil {
		return "", false
	}
	return g.deny(tool, input)
}

type fakeFollow struct{ ev *events }

func (f fakeFollow) Stop(n string) { f.ev.add("stop-follow:" + n) }

type reported struct {
	who  access.Subject
	text string
}

// allowAgents lets every agent past the access seam, so the gate is what
// decides.
type allowAgents struct{}

func (allowAgents) Allow(s access.Subject, _ access.Action, _ access.Resource) bool {
	return s.Kind != 0
}

type env struct {
	m        *Manager
	ev       *events
	plane    *fakePlane
	starter  *fakeStarter
	channels *fakeChannels
	gate     *fakeGate
	reg      *registry.Registry
	prov     *workdir.Provisioner
	store    *harvest.Store
	reports  *[]reported
	now      *time.Time
}

// spawned lists every registered agent but boss, the fixture's own.
func (e *env) spawned() []registry.TempView {
	var out []registry.TempView
	for _, v := range e.reg.Temps() {
		if v.Profile.Name != "boss" {
			out = append(out, v)
		}
	}
	return out
}

// listed is the manager's listing of every agent but boss, the fixture's own.
func (e *env) listed() []Status {
	var out []Status
	for _, s := range e.m.List() {
		if s.Name != "boss" {
			out = append(out, s)
		}
	}
	return out
}

func locate(format string, p core.Profile) (string, bool) {
	if format == "harness-jsonl" {
		return filepath.Join(p.Workdir, ".t"), true
	}
	return "", false
}

func newEnv(t *testing.T, profiles map[string]string, opts ...func(*env)) *env {
	t.Helper()
	root := t.TempDir()
	rdir := filepath.Join(root, "profiles")
	require.NoError(t, os.MkdirAll(rdir, 0o700))
	for name, body := range profiles {
		require.NoError(t, os.WriteFile(filepath.Join(rdir, name+".yaml"), []byte(body), 0o600))
	}
	ev := &events{}
	now := time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)
	e := &env{
		ev: ev, plane: &fakePlane{ev: ev}, starter: &fakeStarter{ev: ev},
		channels: &fakeChannels{ev: ev, names: []string{"local"}, bound: map[string]string{}},
		gate:     &fakeGate{}, reg: registry.New(), now: &now,
		prov: &workdir.Provisioner{Root: filepath.Join(root, "temp"), TempRoot: filepath.Join(root, "tmp")},
	}
	e.store = harvest.New(filepath.Join(root, "harvest"), nil)
	var reps []reported
	e.reports = &reps
	// boss is an agent of alice's, the node's owner, whom an agent spawned by
	// boss or by the operator belongs to
	bossDir := filepath.Join(root, "boss")
	require.NoError(t, os.MkdirAll(bossDir, 0o700))
	require.NoError(t, e.reg.AddTemp(core.Profile{Name: "boss", User: "alice", Tags: []string{"alice"}, Workdir: bossDir}, registry.TempInfo{Created: now, Profile: "lead"}))
	for _, o := range opts {
		o(e)
	}
	e.m = &Manager{
		NodeOwner: func() string { return "alice" },
		Person:    func(n string) bool { return n == "alice" || n == "carol" },
		Registry:  e.reg, Plane: e.plane, Starter: e.starter, Channels: e.channels,
		Workdirs: e.prov, Harvests: e.store,
		LaunchProfiles: func() (*launch.Set, error) { return launch.LoadDir(rdir) },
		Locate:         locate, Gate: e.gate, Follow: fakeFollow{ev},
		Surface: func(_ context.Context, who access.Subject, text string) {
			reps = append(reps, reported{who, text})
			e.reports = &reps
		},
		Now: func() time.Time { return *e.now },
	}
	return e
}

func (e *env) spawn(t *testing.T, name string) core.Profile {
	t.Helper()
	p, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: name, Requester: access.Operator})
	require.NoError(t, err)
	return p
}

func dirs(t *testing.T, dir string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	require.NoError(t, err)
	var out []string
	for _, x := range es {
		out = append(out, x.Name())
	}
	return out
}

// Spawn ---------------------------------------------------------------

func TestSpawnCreatesARegisteredBoundLaunchedAgentInItsOwnWorkdir(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	p := e.spawn(t, "tmp-a")

	assert.Equal(t, "tmp-a", p.Name)
	assert.Equal(t, filepath.Join(e.prov.Root, "tmp-a"), p.Workdir)
	assert.FileExists(t, filepath.Join(p.Workdir, "README.md"))
	assert.Equal(t, "run-agent --name 'tmp-a'", p.Startup.Command)
	assert.Equal(t, filepath.Join(p.Workdir, ".t"), p.Transcript.Path)

	v, ok := e.reg.TempOf("tmp-a")
	require.True(t, ok, "a first-class registered agent")
	assert.Equal(t, "local", v.Info.Channel)
	assert.Equal(t, "researcher", v.Info.Profile)
	assert.Equal(t, *e.now, v.Info.Created)
	assert.Equal(t, "local", e.channels.bound["tmp-a"])
	assert.Equal(t, []string{"bind:tmp-a:local", "start:tmp-a"}, e.ev.all(), "bound before it launches, so its first words already go to its channel")
	require.Len(t, e.starter.got, 1)
	assert.Equal(t, p, e.starter.got[0])
}

func TestSpawnGeneratesANameWhenNoneIsGiven(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	a, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Requester: access.Operator})
	require.NoError(t, err)
	b, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Requester: access.Operator})
	require.NoError(t, err)

	assert.Regexp(t, `^researcher-[0-9a-f]{6}$`, a.Name)
	assert.True(t, harvest.GeneratedFrom(a.Name, "researcher"), "a harvest from before harvests recorded a profile is matched to it by this name (ADR-0089)")
	assert.NotEqual(t, a.Name, b.Name)
	assert.NotEqual(t, a.Workdir, b.Workdir, "isolated from each other")
}

func TestSpawnOfAnUnknownLaunchProfileCreatesNothing(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "nope", Requester: access.Operator})
	require.ErrorIs(t, err, ErrNoProfile)
	assert.Empty(t, dirs(t, e.prov.Root))
	assert.Empty(t, e.spawned())
	assert.Empty(t, e.ev.all())
}

func TestSpawnSeesALaunchProfileInstalledAfterTheNodeStarted(t *testing.T) {
	e := newEnv(t, nil)
	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Requester: access.Operator})
	require.ErrorIs(t, err, ErrNoProfile)

	rdir := filepath.Join(filepath.Dir(e.prov.Root), "profiles")
	require.NoError(t, os.WriteFile(filepath.Join(rdir, "researcher.yaml"), []byte(launchYAML), 0o600))
	_, err = e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Requester: access.Operator})
	require.NoError(t, err)
}

func TestSpawnChannelChoice(t *testing.T) {
	cases := []struct {
		name    string
		names   []string
		want    string
		bound   string
		wantErr bool
	}{
		{"the only channel is the default", []string{"local"}, "", "local", false},
		{"a named channel", []string{"local", "chat"}, "chat", "chat", false},
		{"several channels need a name", []string{"local", "chat"}, "", "", true},
		{"no channel at all", nil, "", "", true},
		{"an unknown channel", []string{"local"}, "nope", "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, map[string]string{"researcher": launchYAML}, func(e *env) { e.channels.names = c.names })
			_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "a", Channel: c.want, Requester: access.Operator})
			if c.wantErr {
				require.ErrorIs(t, err, ErrBadRequest)
				assert.Empty(t, dirs(t, e.prov.Root), "a refused channel provisions nothing")
				assert.Empty(t, e.spawned())
				return
			}
			require.NoError(t, err)
			assert.Equal(t, c.bound, e.channels.bound["a"])
		})
	}
}

func TestSpawnRefusesABadName(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	for _, name := range []string{"Bad", "a/b", "../x", "a b"} {
		_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: name, Requester: access.Operator})
		require.ErrorIs(t, err, ErrBadRequest, name)
	}
	assert.Empty(t, dirs(t, e.prov.Root))
}

func TestSpawnOverAStoppedAgentsNameChangesNothing(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	// boss is the stopped agent newEnv adds
	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "boss", Requester: access.Operator})
	require.ErrorIs(t, err, registry.ErrDuplicate)
	assert.Empty(t, dirs(t, e.prov.Root), "the workdir made for the refused agent is removed")
	assert.Empty(t, e.channels.bound)
	_, _, ok := e.reg.Lookup("boss")
	assert.True(t, ok)
	assert.Empty(t, e.spawned())
	assert.NotContains(t, e.ev.all(), "start:boss")
}

func TestSpawnOverALiveAgentLeavesItAlone(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	first := e.spawn(t, "tmp-a")
	require.NoError(t, os.WriteFile(filepath.Join(first.Workdir, "work.txt"), []byte("mine"), 0o600))

	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "tmp-a", Requester: access.Operator})
	require.Error(t, err)
	assert.FileExists(t, filepath.Join(first.Workdir, "work.txt"), "the live agent's files are untouched")
	assert.Len(t, e.spawned(), 1)
}

func TestSpawnLaunchFailureUndoesEverything(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML}, func(e *env) { e.starter.fail = errors.New("tmux broke") })
	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "tmp-a", Requester: access.Operator})
	require.Error(t, err)

	assert.Empty(t, e.spawned())
	assert.Empty(t, dirs(t, e.prov.Root))
	assert.Empty(t, e.channels.bound)
	assert.Equal(t, []string{"bind:tmp-a:local", "start:tmp-a", "kill:tmp-a", "stop-follow:tmp-a", "unbind:tmp-a"}, e.ev.all(), "session, follower and binding are taken back too")
	_, err = e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "tmp-a", Requester: access.Operator})
	assert.Error(t, err, "still failing, but not because of leftovers")
	assert.NotContains(t, err.Error(), "already exists")
}

func TestSpawnThatNeverBecomesReadyKeepsTheAgentForTheOperator(t *testing.T) {
	notReady := &control.ReadinessError{Agent: "tmp-a", Timeout: time.Second}
	e := newEnv(t, map[string]string{"researcher": launchYAML}, func(e *env) { e.starter.fail = notReady })

	p, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "tmp-a", Requester: access.Operator})
	require.Error(t, err)
	assert.ErrorAs(t, err, &notReady, "the readiness error is still the cause")
	assert.Contains(t, err.Error(), "killing it removes it")
	assert.Equal(t, "tmp-a", p.Name, "the name comes back so the operator can find it")

	_, ok := e.reg.TempOf("tmp-a")
	assert.True(t, ok, "registered: an agent is removed only by an explicit kill")
	assert.DirExists(t, p.Workdir)
	assert.NotContains(t, e.ev.all(), "kill:tmp-a", "its session is left running to inspect")
}

func TestSpawnWithNoWayToLocateTheTranscriptUndoesTheWorkdir(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.m.Locate = func(string, core.Profile) (string, bool) { return "", false }
	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "tmp-a", Requester: access.Operator})
	require.Error(t, err)
	assert.Empty(t, dirs(t, e.prov.Root))
	assert.Empty(t, e.spawned())
	assert.Empty(t, e.ev.all(), "nothing was started")
}

func TestAnAgentCannotSpawnByDefault(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "a", Requester: access.Agent("boss")})
	require.ErrorIs(t, err, ErrNotFound)
	assert.Empty(t, e.gate.got, "the gate is not even asked: access said no first")
	assert.Empty(t, dirs(t, e.prov.Root))
	assert.Empty(t, e.spawned())

	_, err = e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "a", Requester: access.Subject{}})
	require.ErrorIs(t, err, ErrNotFound, "nobody is not allowed either")
}

func TestAnAgentSpawnPassesAccessThenTheGate(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML}, func(e *env) { e.gate.allow = true })
	e.m.Auth = allowAgents{}
	e.m.Carries = carrying("boss", "research")

	p, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "a", Requester: access.Agent("boss")})
	require.NoError(t, err)
	assert.Equal(t, "a", p.Name)
	require.Len(t, e.gate.got, 1)
	assert.Equal(t, "boss", e.gate.got[0].Agent)
	assert.Equal(t, "pao.spawn", e.gate.got[0].Tool)
	assert.JSONEq(t, `{"profile":"researcher","agent":"a"}`, string(e.gate.got[0].Input))
}

func TestAGateDenialStopsAnAgentSpawn(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.m.Auth = allowAgents{}
	e.m.Carries = carrying("boss", "research")
	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "a", Requester: access.Agent("boss")})
	require.ErrorIs(t, err, ErrDenied)
	assert.Contains(t, err.Error(), "no thanks")
	assert.Empty(t, dirs(t, e.prov.Root))
	assert.Empty(t, e.spawned())
}

func TestNoGateMeansNoAgentRequestGoesThrough(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.m.Auth = allowAgents{}
	e.m.Carries = carrying("boss", "research")
	e.m.Gate = nil
	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "a", Requester: access.Agent("boss")})
	require.ErrorIs(t, err, ErrDenied)
	assert.Empty(t, e.spawned())
}

func TestNoGateStillLetsTheOperatorSpawn(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.m.Gate = nil
	e.spawn(t, "a")
	assert.Len(t, e.spawned(), 1)
}

// Kill ----------------------------------------------------------------

func TestKillStopsThenHarvestsThenDestroysThenUnregisters(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	p := e.spawn(t, "tmp-a")
	require.NoError(t, os.WriteFile(filepath.Join(p.Workdir, "result.txt"), []byte("the answer"), 0o600))

	var harvestsWhenStopped int
	var workdirWhenStopped bool
	e.plane.atKill = func(core.Profile) {
		list, _ := e.store.List(access.Operator)
		harvestsWhenStopped = len(list)
		_, err := os.Stat(filepath.Join(p.Workdir, "result.txt"))
		workdirWhenStopped = err == nil
	}

	res, err := e.m.Kill(context.Background(), KillRequest{Name: "tmp-a", Requester: access.Operator})
	require.NoError(t, err)

	assert.Zero(t, harvestsWhenStopped, "the session is stopped before anything is copied")
	assert.True(t, workdirWhenStopped, "and the workdir is intact when it is stopped")
	assert.True(t, res.Harvest.Complete)
	assert.False(t, res.WorkdirKept)
	got, err := e.store.Read(access.Operator, res.Harvest.ID, "result.txt")
	require.NoError(t, err)
	assert.Equal(t, "the answer", string(got), "the agent's output survived its teardown")
	assert.NoDirExists(t, p.Workdir)
	_, ok := e.reg.TempOf("tmp-a")
	assert.False(t, ok)
	assert.Empty(t, e.channels.bound)
	assert.Equal(t, []string{"bind:tmp-a:local", "start:tmp-a", "kill:tmp-a", "stop-follow:tmp-a", "unbind:tmp-a"}, e.ev.all())
	assert.Equal(t, "operator", res.Harvest.Requester)
	assert.Equal(t, []string{"researcher"}, res.Harvest.Tags)
	assert.Equal(t, "researcher", res.Harvest.Profile, "the harvest records the profile the agent was spawned from")
}

func TestKillReportsTheHarvestToWhoeverAsked(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.spawn(t, "tmp-a")
	res, err := e.m.Kill(context.Background(), KillRequest{Name: "tmp-a", Requester: access.Operator})
	require.NoError(t, err)

	require.Len(t, *e.reports, 1)
	assert.Equal(t, access.Operator, (*e.reports)[0].who)
	assert.Contains(t, (*e.reports)[0].text, res.Harvest.ID)
	assert.Contains(t, (*e.reports)[0].text, "README.md")
}

func TestKillOfAnUnknownAgentTouchesNothing(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})

	for _, name := range []string{"missing", ""} {
		_, err := e.m.Kill(context.Background(), KillRequest{Name: name, Requester: access.Operator})
		require.ErrorIs(t, err, ErrNotFound, name)
	}
	assert.Empty(t, e.ev.all(), "no session was stopped")
	_, _, ok := e.reg.Lookup("boss")
	assert.True(t, ok)
}

func TestAFailedStopDestroysNothing(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	p := e.spawn(t, "tmp-a")
	e.plane.fail = errors.New("tmux says no")

	_, err := e.m.Kill(context.Background(), KillRequest{Name: "tmp-a", Requester: access.Operator})
	require.Error(t, err)

	assert.DirExists(t, p.Workdir)
	_, ok := e.reg.TempOf("tmp-a")
	assert.True(t, ok)
	list, _ := e.store.List(access.Operator)
	assert.Empty(t, list)
	assert.Empty(t, *e.reports)
}

func TestAFailedHarvestKeepsEverythingAndTheKillCanBeRetried(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read anything")
	}
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	p := e.spawn(t, "tmp-a")
	locked := filepath.Join(p.Workdir, "locked")
	require.NoError(t, os.WriteFile(locked, []byte("x"), 0o000))

	_, err := e.m.Kill(context.Background(), KillRequest{Name: "tmp-a", Requester: access.Operator})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "can be retried")

	assert.FileExists(t, locked, "nothing was destroyed")
	v, ok := e.reg.TempOf("tmp-a")
	require.True(t, ok, "still registered")
	assert.Equal(t, core.Stopped, v.State)
	list, _ := e.store.List(access.Operator)
	assert.Empty(t, list, "no half harvest is listed")
	assert.Empty(t, *e.reports)

	require.NoError(t, os.Chmod(locked, 0o600))
	res, err := e.m.Kill(context.Background(), KillRequest{Name: "tmp-a", Requester: access.Operator})
	require.NoError(t, err, "the retry works")
	assert.True(t, res.Harvest.Complete)
	assert.NoDirExists(t, p.Workdir)
}

func TestAnIncompleteHarvestKeepsTheWorkdirAndSaysWhere(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML}, func(e *env) {
		e.store = harvest.New(filepath.Join(filepath.Dir(e.prov.Root), "harvest"), nil, harvest.WithLimits(1, 1<<20))
	})
	p := e.spawn(t, "tmp-a")
	require.NoError(t, os.WriteFile(filepath.Join(p.Workdir, "second.txt"), []byte("more"), 0o600))

	res, err := e.m.Kill(context.Background(), KillRequest{Name: "tmp-a", Requester: access.Operator})
	require.NoError(t, err)

	assert.False(t, res.Harvest.Complete)
	assert.True(t, res.WorkdirKept)
	left, err := e.m.Left(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []Left{{Name: "tmp-a", Reason: ReasonIncomplete}}, left)
	assert.DirExists(t, p.Workdir, "work that was not captured is not destroyed")
	_, ok := e.reg.TempOf("tmp-a")
	assert.False(t, ok, "the agent is gone; only its files remain")
	require.Len(t, *e.reports, 1)
	assert.Contains(t, (*e.reports)[0].text, "INCOMPLETE")
	assert.Contains(t, (*e.reports)[0].text, p.Workdir)

	_, err = e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "tmp-a", Requester: access.Operator})
	require.Error(t, err, "the name stays taken until the operator deals with the kept files")
	assert.DirExists(t, p.Workdir)
}

func TestAnAgentKillIsDeniedByDefaultAndLooksLikeNoSuchAgent(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	p := e.spawn(t, "tmp-a")

	_, denied := e.m.Kill(context.Background(), KillRequest{Name: "tmp-a", Requester: access.Agent("boss")})
	_, missing := e.m.Kill(context.Background(), KillRequest{Name: "no-such", Requester: access.Agent("boss")})
	assert.Equal(t, missing, denied, "a refusal does not reveal that the agent exists")
	_, zero := e.m.Kill(context.Background(), KillRequest{Name: "tmp-a", Requester: access.Subject{}})
	assert.ErrorIs(t, zero, ErrNotFound)

	assert.Empty(t, e.gate.got, "access said no, so the gate is not asked")
	assert.NotContains(t, e.ev.all(), "kill:tmp-a")
	assert.DirExists(t, p.Workdir)
	_, ok := e.reg.TempOf("tmp-a")
	assert.True(t, ok)
}

func TestAnAgentKillThatAccessAllowsStillNeedsTheGate(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.m.Auth = allowAgents{}
	p := e.spawn(t, "tmp-a")

	_, err := e.m.Kill(context.Background(), KillRequest{Name: "tmp-a", Requester: access.Agent("boss")})
	require.ErrorIs(t, err, ErrDenied)
	assert.Contains(t, err.Error(), "no thanks")
	require.Len(t, e.gate.got, 1)
	assert.Equal(t, "boss", e.gate.got[0].Agent)
	assert.Equal(t, "pao.kill", e.gate.got[0].Tool)
	assert.JSONEq(t, `{"agent":"tmp-a"}`, string(e.gate.got[0].Input))
	assert.DirExists(t, p.Workdir)
	assert.NotContains(t, e.ev.all(), "kill:tmp-a")
	list, _ := e.store.List(access.Operator)
	assert.Empty(t, list)
}

func TestAnApprovedAgentKillHarvestsAndTellsTheAgent(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML}, func(e *env) { e.gate.allow = true })
	e.m.Auth = allowAgents{}
	e.spawn(t, "tmp-a")

	res, err := e.m.Kill(context.Background(), KillRequest{Name: "tmp-a", Requester: access.Agent("boss")})
	require.NoError(t, err)

	assert.Equal(t, "agent:boss", res.Harvest.Requester)
	require.Len(t, *e.reports, 1)
	assert.Equal(t, access.Agent("boss"), (*e.reports)[0].who, "the harvest goes to whoever asked, here the agent")
	_, ok := e.reg.TempOf("tmp-a")
	assert.False(t, ok)
}

func TestTwoKillsOfOneAgentHarvestOnce(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.spawn(t, "tmp-a")

	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = e.m.Kill(context.Background(), KillRequest{Name: "tmp-a", Requester: access.Operator})
		}()
	}
	wg.Wait()

	assert.Equal(t, 1, countNil(errs), "exactly one kill succeeds")
	for _, err := range errs {
		if err != nil {
			assert.ErrorIs(t, err, ErrNotFound)
		}
	}
	list, _ := e.store.List(access.Operator)
	assert.Len(t, list, 1)
}

func countNil(errs []error) int {
	n := 0
	for _, e := range errs {
		if e == nil {
			n++
		}
	}
	return n
}

func TestAKilledNameCanBeSpawnedAgain(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.spawn(t, "tmp-a")
	first, err := e.m.Kill(context.Background(), KillRequest{Name: "tmp-a", Requester: access.Operator})
	require.NoError(t, err)
	e.spawn(t, "tmp-a")
	second, err := e.m.Kill(context.Background(), KillRequest{Name: "tmp-a", Requester: access.Operator})
	require.NoError(t, err)
	assert.NotEqual(t, first.Harvest.ID, second.Harvest.ID, "each life of a name has its own harvest")
}

// List ----------------------------------------------------------------

func TestListShowsTheFlagAndNeverKills(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.spawn(t, "b")
	e.spawn(t, "a")

	got := e.listed()
	require.Len(t, got, 2)
	assert.Equal(t, "a", got[0].Name)
	assert.Equal(t, registry.FlagActive, got[0].Flag)
	assert.Equal(t, "researcher", got[0].Profile)
	assert.Equal(t, "local", got[0].Channel)

	*e.now = e.now.Add(11 * time.Minute)
	e.reg.Touch("b", *e.now, true)
	got = e.listed()
	assert.Equal(t, registry.FlagUnused, got[0].Flag, "never given a message")
	assert.Equal(t, registry.FlagActive, got[1].Flag)

	*e.now = e.now.Add(24 * time.Hour)
	got = e.listed()
	assert.Equal(t, registry.FlagUnused, got[0].Flag)
	assert.Equal(t, registry.FlagIdle, got[1].Flag)
	assert.Len(t, e.spawned(), 2, "flagging never removes an agent")
	assert.NotContains(t, e.ev.all(), "kill:a")
	assert.NotContains(t, e.ev.all(), "kill:b")
}

func TestListUsesConfiguredThresholds(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	th := registry.Thresholds{UnusedAfter: time.Minute, IdleAfter: time.Minute}
	e.m.Thresholds = func() registry.Thresholds { return th }
	e.spawn(t, "a")
	*e.now = e.now.Add(2 * time.Minute)
	assert.Equal(t, registry.FlagUnused, e.listed()[0].Flag)
	th = registry.Thresholds{UnusedAfter: time.Hour, IdleAfter: time.Hour}
	assert.Equal(t, registry.FlagActive, e.listed()[0].Flag, "the thresholds are read at each listing, so a reload is seen")
}

func TestSpawnRefusesAProfileTheNodeCannotRunBeforeStartingAnything(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.m.Check = func(p core.Profile) error { return errors.New("no reader for " + p.Transcript.Format) }

	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "a", Requester: access.Operator})
	require.ErrorIs(t, err, ErrBadRequest)
	assert.Contains(t, err.Error(), "no reader for harness-jsonl")
	assert.Empty(t, dirs(t, e.prov.Root))
	assert.Empty(t, e.spawned())
	assert.Empty(t, e.ev.all())
}

func TestAnUnknownLaunchProfileLooksLikeADeniedOneToAnyoneButTheOperator(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.m.Auth = allowAgents{}
	e.gate.allow = true

	_, unknown := e.m.Spawn(context.Background(), SpawnRequest{Profile: "nope", Name: "a", Requester: access.Agent("boss")})
	e.m.Auth = nil
	_, denied := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "a", Requester: access.Agent("boss")})
	assert.Equal(t, denied, unknown, "an agent cannot tell a profile that does not exist from one it may not use")

	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "nope", Name: "a", Requester: access.Subject{}})
	assert.ErrorIs(t, err, ErrNotFound)
	_, err = e.m.Spawn(context.Background(), SpawnRequest{Profile: "nope", Name: "a", Requester: access.Operator})
	assert.ErrorIs(t, err, ErrNoProfile, "the operator is told which")
}

func TestSpawnRefusesTheNamesPaoSpeaksAsAndItsCommandWords(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	for _, name := range append(slices.Clone(core.ReservedNames), core.CommandWords...) {
		_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: name, Requester: access.Operator})
		require.ErrorIs(t, err, ErrBadRequest, name)
	}
	assert.Empty(t, dirs(t, e.prov.Root))
	assert.Empty(t, e.spawned())
}

func TestAnUnauthorizedAgentRequestIsStillRefused(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "a", Requester: access.Agent("boss")})
	require.ErrorIs(t, err, ErrNotFound)
	e.spawn(t, "b")
	_, err = e.m.Kill(context.Background(), KillRequest{Name: "b", Requester: access.Agent("boss")})
	require.ErrorIs(t, err, ErrNotFound)
}

func TestNoReportLeavesTheReportToTheCaller(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.spawn(t, "a")
	res, err := e.m.Kill(context.Background(), KillRequest{Name: "a", Requester: access.Operator, NoReport: true})
	require.NoError(t, err)
	assert.NotEmpty(t, res.Harvest.ID, "the result still carries the harvest")
	assert.Empty(t, *e.reports, "but nothing was posted to this node's operator")
}

// grantsOf is a fixed grant list for the access matrix.
type grantsOf []access.Grant

func (g grantsOf) Of(s access.Subject) []access.Grant {
	var out []access.Grant
	for _, x := range g {
		if x.Subject == s {
			out = append(out, x)
		}
	}
	return out
}

func agentTag(who access.Subject, tag string) access.Grant {
	return access.Grant{Subject: who, Kind: access.ResourceAgent, Tag: tag}
}

func TestASpawnCarriesTheLaunchProfilesTagsAndTheExtraOnesEachOnce(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.m.Auth = access.Matrix{Grants: grantsOf{agentTag(access.Operator, "research"), agentTag(access.Operator, "night")}}
	p, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "a", Tags: []string{"night", "research", "night"}, Requester: access.Operator})
	require.NoError(t, err)
	assert.Equal(t, []string{"night", "research", "researcher"}, p.Tags)
	v, ok := e.reg.TempOf("a")
	require.True(t, ok)
	assert.Equal(t, []string{"night", "research", "researcher"}, v.Profile.Tags, "the tags the matrix reads the agent by")
}

func TestAnExtraTagMustBeOneTheRequesterHoldsByTag(t *testing.T) {
	boss := access.Agent("boss")
	for name, grants := range map[string]grantsOf{
		"only the profile's tag": {agentTag(boss, "research")},
		"a name grant":           {agentTag(boss, "research"), {Subject: boss, Kind: access.ResourceAgent, Name: "a"}},
		"another's tag":          {agentTag(boss, "research"), agentTag(access.Agent("other"), "night")},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, map[string]string{"researcher": launchYAML}, func(e *env) { e.gate.allow = true })
			e.m.Auth = access.Matrix{Grants: grants}
			e.m.Carries = carrying("boss", "research", "night")
			_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "a", Tags: []string{"night"}, Requester: boss})
			require.ErrorIs(t, err, ErrNotFound, "refused as an agent that does not exist")
			assert.Empty(t, e.gate.got, "and the gate is not asked")
			assert.Empty(t, dirs(t, e.prov.Root))
			assert.Empty(t, e.spawned())
		})
	}
}

func TestAnExtraTagIsAskedOfTheGateWithTheSpawn(t *testing.T) {
	boss := access.Agent("boss")
	e := newEnv(t, map[string]string{"researcher": launchYAML}, func(e *env) { e.gate.allow = true })
	e.m.Auth = access.Matrix{Grants: grantsOf{agentTag(boss, "research"), agentTag(boss, "night")}}
	e.m.Carries = carrying("boss", "research", "night")
	p, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "a", Tags: []string{"night", "research"}, Requester: boss})
	require.NoError(t, err)
	assert.Equal(t, []string{"night", "research", "researcher"}, p.Tags)
	require.Len(t, e.gate.got, 1)
	assert.JSONEq(t, `{"profile":"researcher","agent":"a","tags":"night,research"}`, string(e.gate.got[0].Input), "the operator is told what the agent will carry")
}

func TestTheLaunchProfilesOwnTagNeedsNoMoreThanTheSpawnDoes(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.m.Auth = access.Matrix{Grants: grantsOf{agentTag(access.Operator, "research")}}
	p, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "a", Tags: []string{"research"}, Requester: access.Operator})
	require.NoError(t, err)
	assert.Equal(t, []string{"research", "researcher"}, p.Tags)
}

// TestTheOperatorHoldsEveryTagItLaunchesWith pins ADR-0068 point 4: holding
// is about giving, and the operator holds every tag, granted or not.
func TestTheOperatorHoldsEveryTagItLaunchesWith(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.m.Auth = access.Matrix{Grants: grantsOf{}}
	p, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "a", Tags: []string{"night"}, Requester: access.Operator})
	require.NoError(t, err, "no grant on research or night, and the operator still launches with both")
	assert.Equal(t, []string{"night", "researcher"}, p.Tags)
}

func TestAMalformedTagIsABadRequest(t *testing.T) {
	for _, tag := range []string{"", "two words", "tab\there", "line\n"} {
		e := newEnv(t, map[string]string{"researcher": launchYAML})
		_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "a", Tags: []string{tag}, Requester: access.Operator})
		require.ErrorIs(t, err, ErrBadRequest, "%q", tag)
		assert.Empty(t, e.spawned())
	}
}

func TestADenyRuleRefusesMatchingHumanLaunches(t *testing.T) {
	pol, err := gate.LoadPolicy(filepath.Join(t.TempDir(), "policy.json"),
		gate.Rule{Tool: "pao." + string(access.Spawn), Match: `"agent":"forbidden"`, Effect: gate.EffectDeny})
	require.NoError(t, err)
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	// No asker: the operator is never asked, so a question would fail the test.
	e.m.Gate = &gate.Gate{Policy: pol}

	_, err = e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "forbidden", Requester: access.Operator})
	require.ErrorIs(t, err, ErrDenied)
	assert.Contains(t, err.Error(), "denied by policy")
	assert.Empty(t, e.spawned())

	e.m.TagPolicy.Person = func(string) (bool, []string) { return false, []string{"night"} }
	_, err = e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "forbidden", Tags: []string{"night"}, Requester: access.Person("carol")})
	require.ErrorIs(t, err, ErrDenied)
	e.spawn(t, "allowed")
	assert.Len(t, e.spawned(), 1, "a spawn no deny matches goes through unasked, as before")
}

func TestAKillEndsTheAgentsRunsAfterItStopsAndBeforeTheHarvestTakesTheirOutput(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	p := e.spawn(t, "tmp-a")
	stopped := false
	e.plane.atKill = func(core.Profile) { stopped = true }
	var ended []string
	e.m.EndRuns = func(_ context.Context, agent string) {
		ended = append(ended, agent)
		assert.True(t, stopped, "after the agent is stopped, so it starts no more")
		require.NoError(t, os.WriteFile(filepath.Join(p.Workdir, "run-output.txt"), []byte("half of it"), 0o600))
	}
	res, err := e.m.Kill(context.Background(), KillRequest{Name: "tmp-a", Requester: access.Operator})
	require.NoError(t, err)
	assert.Equal(t, []string{"tmp-a"}, ended)
	got, err := e.store.Read(access.Operator, res.Harvest.ID, "run-output.txt")
	require.NoError(t, err)
	assert.Equal(t, "half of it", string(got), "what the ended run kept is harvested")
}

// TestCarryingATagNeverLetsAnAgentPutItOnAnother pins ADR-0065 point 8 and
// ADR-0068 point 3: an agent that carries alice, alice's agent, does not
// thereby hold alice, so it cannot spawn a child tagged alice that would
// receive alice's tasks; only a spawn grant on alice, with carrying it, lets
// it.
func TestCarryingATagNeverLetsAnAgentPutItOnAnother(t *testing.T) {
	boss := access.Agent("boss")
	carries := func(agent string) []string {
		if agent == "boss" {
			return []string{"alice", "research"}
		}
		return nil
	}
	e := newEnv(t, map[string]string{"researcher": launchYAML}, func(e *env) { e.gate.allow = true })
	e.m.Auth = access.Matrix{Grants: grantsOf{agentTag(boss, "research")}, Carries: carries}
	e.m.Carries = carries
	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "a", Tags: []string{"alice"}, Requester: boss})
	require.ErrorIs(t, err, ErrNotFound, "carrying alice is not holding it")
	assert.Empty(t, e.spawned())

	e.m.Auth = access.Matrix{Grants: grantsOf{agentTag(boss, "research"), agentTag(boss, "alice")}, Carries: carries}
	p, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "a", Tags: []string{"alice"}, Requester: boss})
	require.NoError(t, err, "a grant reaching agents tagged alice is holding it")
	assert.Equal(t, []string{"alice", "researcher"}, p.Tags)
}

// TestAnAgentLaunchesOnlyWithTagsItCarriesAndIsGranted pins ADR-0068 points 3
// and 5: every tag the child will carry, the profile's included, is held by the
// launcher on its own, carried and granted; a grant on a tag the launcher does
// not carry gives it nothing, and one held tag never stands in for another.
func TestAnAgentLaunchesOnlyWithTagsItCarriesAndIsGranted(t *testing.T) {
	boss := access.Agent("boss")
	for name, c := range map[string]struct {
		grants  grantsOf
		carries []string
		extra   []string
	}{
		"granted, not carried":                    {grantsOf{agentTag(boss, "research"), agentTag(boss, "night")}, []string{"research"}, []string{"night"}},
		"the profile's tag carried, not granted":  {grantsOf{agentTag(boss, "night")}, []string{"research", "night"}, []string{"night"}},
		"the profile's tag granted, not carried":  {grantsOf{agentTag(boss, "research")}, nil, nil},
		"one held tag for a profile with another": {grantsOf{agentTag(boss, "night")}, []string{"night"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, map[string]string{"researcher": launchYAML}, func(e *env) { e.gate.allow = true })
			e.m.Auth = access.Matrix{Grants: c.grants}
			e.m.Carries = carrying("boss", c.carries...)
			_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "a", Tags: append(c.extra, "research"), Requester: boss})
			require.ErrorIs(t, err, ErrNotFound)
			assert.Empty(t, e.gate.got, "refused before the gate is asked")
			assert.Empty(t, e.spawned())
		})
	}
}

// carrying is an agent's carried tags as the node reads them.
func carrying(agent string, tags ...string) func(string) []string {
	return func(name string) []string {
		if name == agent {
			return tags
		}
		return nil
	}
}

// TestOneHeldLaunchTagNeverStandsInForTheOthers pins ADR-0068 point 3 against
// a profile of two tags: holding one of them once let the whole profile through.
func TestOneHeldLaunchTagNeverStandsInForTheOthers(t *testing.T) {
	boss := access.Agent("boss")
	e := newEnv(t, map[string]string{"researcher": launchYAML}, func(e *env) { e.gate.allow = true })
	e.m.Auth = access.Matrix{Grants: grantsOf{agentTag(boss, "research")}}
	e.m.Carries = carrying("boss", "research", "night")
	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "a", Tags: []string{"research", "night"}, Requester: boss})
	require.ErrorIs(t, err, ErrNotFound, "night is the profile's, and boss is not granted it")
	assert.Empty(t, e.spawned())

	e.m.Auth = access.Matrix{Grants: grantsOf{agentTag(boss, "research"), agentTag(boss, "night")}}
	p, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "a", Tags: []string{"research", "night"}, Requester: boss})
	require.NoError(t, err)
	assert.Equal(t, []string{"research", "night", "researcher"}, p.Tags)
}

// User (ADR-0078) -----------------------------------------------------

func TestEveryAgentTheOperatorSpawnsBelongsToTheNodesOwnerOrTheUserItNames(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	spawn := func(name, user string) (core.Profile, error) {
		return e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: name, User: user, Requester: access.Operator})
	}

	p, err := spawn("a", "")
	require.NoError(t, err)
	assert.Equal(t, "alice", p.User, "the node's owner, whom the operator acts for")
	assert.NotContains(t, p.Tags, "alice", "with the owner tag")
	v, _ := e.reg.TempOf("a")
	assert.Equal(t, "alice", v.Profile.User)
	assert.Equal(t, "operator", v.Info.Launcher, "who launched it is kept")

	p, err = spawn("b", "carol")
	require.NoError(t, err)
	assert.Equal(t, "carol", p.User, "a person on the node, named")
	assert.Equal(t, []string{"researcher"}, p.Tags, "carol's owner tag, not alice's")

	_, err = spawn("c", "bob")
	require.ErrorIs(t, err, ErrBadRequest)
	assert.ErrorContains(t, err, `user "bob" is no person on this node`)

	e.m.NodeOwner = func() string { return "" }
	_, err = spawn("d", "")
	require.ErrorIs(t, err, ErrBadRequest)
	assert.ErrorContains(t, err, "the node has no owner", "an agent with no user is never made")
	_, ok := e.reg.TempOf("d")
	assert.False(t, ok)
	assert.NotContains(t, dirs(t, e.prov.Root), "d", "refused before anything is made")
	p, err = spawn("d", "carol")
	require.NoError(t, err, "a named user needs no owner")
	assert.Equal(t, "carol", p.User)
}

func TestPersonLaunchRestrictions(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	req := SpawnRequest{Profile: "researcher", Name: "a", Requester: access.Person("carol")}
	e.m.TagPolicy.Person = func(string) (bool, []string) { return false, nil }
	_, err := e.m.Spawn(t.Context(), req)
	require.ErrorIs(t, err, ErrNotFound)
	e.m.TagPolicy.Person = func(string) (bool, []string) { return false, []string{"night"} }
	_, err = e.m.Spawn(t.Context(), req)
	require.ErrorIs(t, err, ErrNotFound)
	req.Tags = []string{"other"}
	_, err = e.m.Spawn(context.Background(), req)
	require.ErrorIs(t, err, ErrNotFound)
	req.Tags = nil
	e.m.Undefined = func([]string) (string, bool) { return "", false }
	_, err = e.m.Spawn(context.Background(), req)
	require.ErrorIs(t, err, ErrNotFound)

	req.Tags = []string{"night"}
	e.m.Undefined = nil
	e.channels.names = append(e.channels.names, "private")
	req.Channel = "private"
	e.m.CheckOutput = func(user, channel string) error {
		assert.Equal(t, req.Requester.Name, user)
		assert.Equal(t, req.Channel, channel)
		return errors.New("channel belongs to another person")
	}
	_, err = e.m.Spawn(context.Background(), req)
	require.ErrorContains(t, err, "channel belongs to another person")
	assert.Empty(t, e.spawned())
}

func TestPersonLaunchWithProfileTagAlone(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.m.TagPolicy.Person = func(string) (bool, []string) { return false, []string{"researcher"} }
	e.m.Undefined = func([]string) (string, bool) { return "", false }
	req := SpawnRequest{Profile: "researcher", Name: "a", Requester: access.Person("carol")}
	p, err := e.m.Spawn(t.Context(), req)
	require.NoError(t, err)
	assert.Equal(t, req.Requester.Name, p.User)
}

func TestPersonOwnsTheirLaunch(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.m.TagPolicy.Person = func(string) (bool, []string) { return false, []string{"night"} }
	req := SpawnRequest{Profile: "researcher", Name: "a", Tags: []string{"night"}, Requester: access.Person("carol")}
	p, err := e.m.Spawn(context.Background(), req)
	require.NoError(t, err)
	assert.Equal(t, "carol", p.User)
	v, ok := e.reg.TempOf("a")
	require.True(t, ok)
	assert.Equal(t, "carol", v.Profile.User)
	assert.Equal(t, "person:carol", v.Info.Launcher)

	req.Name, req.User = "b", "alice"
	_, err = e.m.Spawn(context.Background(), req)
	require.ErrorIs(t, err, ErrBadRequest)
	req.User, req.Requester = "", access.Person("unknown")
	_, err = e.m.Spawn(context.Background(), req)
	require.ErrorIs(t, err, ErrBadRequest)
	_, ok = e.reg.TempOf("b")
	assert.False(t, ok)
}

func TestAnAgentPassesItsOwnUserToTheAgentsItSpawns(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.m.Auth = allowAgents{}
	e.m.Carries = carrying("boss", "research")
	e.gate.allow = true
	p, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "a", Requester: access.Agent("boss")})
	require.NoError(t, err)
	assert.Equal(t, "alice", p.User, "boss's user, passed down")
	assert.NotContains(t, p.Tags, "alice", "with its owner tag, which boss carries itself")
	v, _ := e.reg.TempOf("a")
	assert.Equal(t, "agent:boss", v.Info.Launcher)

	_, err = e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "b", User: "alice", Requester: access.Agent("boss")})
	assert.ErrorIs(t, err, ErrBadRequest, "an agent names no user")

	require.NoError(t, e.reg.AddTemp(core.Profile{Name: "stray"}, registry.TempInfo{Created: *e.now, Profile: "lead"}))
	e.m.Carries = carrying("stray", "research")
	_, err = e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "c", Requester: access.Agent("stray")})
	require.ErrorIs(t, err, ErrBadRequest)
	assert.ErrorContains(t, err, `agent "stray" belongs to no user`)
	e.m.Carries = carrying("elsewhere", "research")
	_, err = e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "d", Requester: access.Agent("elsewhere")})
	assert.ErrorContains(t, err, `agent "elsewhere" is not on this node`, "an agent of unknown name cannot pass on a user")
}

// Answering (ADR-0079) -------------------------------------------------

// fakeAnswerer records what the manager asks of the channels' defaults. chat
// is a channel that takes chat; held is the agent that answers there now.
type fakeAnswerer struct {
	ev        *events
	chat      map[string]bool
	held      map[string]string
	mayErr    error
	answerErr error
}

func (a *fakeAnswerer) MayAnswer(ch, user string, takeOver bool) (bool, error) {
	a.ev.add(fmt.Sprintf("may:%s:%s:%t", ch, user, takeOver))
	if !a.chat[ch] {
		return false, nil
	}
	if a.mayErr != nil {
		return false, a.mayErr
	}
	if a.held[ch] != "" && !takeOver {
		return false, errors.New("channel has an agent")
	}
	return true, nil
}

func (a *fakeAnswerer) Answer(ch, agent string, takeOver bool) (string, error) {
	a.ev.add(fmt.Sprintf("answer:%s:%s:%t", ch, agent, takeOver))
	if a.answerErr != nil {
		return "", a.answerErr
	}
	prev := a.held[ch]
	a.held[ch] = agent
	return prev, nil
}

func (a *fakeAnswerer) Release(ch, agent string) {
	a.ev.add("release:" + ch + ":" + agent)
	if a.held[ch] == agent {
		delete(a.held, ch)
	}
}

func answering(e *env) *fakeAnswerer {
	a := &fakeAnswerer{ev: e.ev, chat: map[string]bool{"chat": true}, held: map[string]string{}}
	e.channels.names = []string{"local", "chat"}
	e.m.Answer = a
	return a
}

func TestTheOperatorsLaunchOntoAChatChannelAnswersThereAndKillReleasesIt(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	a := answering(e)

	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "tmp-a", Channel: "chat", Requester: access.Operator})
	require.NoError(t, err)
	assert.Equal(t, "tmp-a", a.held["chat"])
	ev := e.ev.all()
	assert.Less(t, slices.Index(ev, "bind:tmp-a:chat"), slices.Index(ev, "answer:chat:tmp-a:false"), "it answers once its output is bound")
	assert.Less(t, slices.Index(ev, "answer:chat:tmp-a:false"), slices.Index(ev, "start:tmp-a"))
	require.Len(t, e.listed(), 1)
	assert.Equal(t, "chat", e.listed()[0].Answers)

	_, err = e.m.Kill(context.Background(), KillRequest{Name: "tmp-a", Requester: access.Operator})
	require.NoError(t, err)
	ev = e.ev.all()
	assert.Less(t, slices.Index(ev, "kill:tmp-a"), slices.Index(ev, "release:chat:tmp-a"), "a stopped agent gives its channel back")
	assert.Empty(t, a.held)
}

func TestALaunchOntoTheLocalChannelIsOutputOnly(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	a := answering(e)
	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "tmp-a", Channel: "local", Requester: access.Operator})
	require.NoError(t, err)
	assert.Empty(t, a.held)
	assert.Empty(t, e.listed()[0].Answers)
	_, err = e.m.Kill(context.Background(), KillRequest{Name: "tmp-a", Requester: access.Operator})
	require.NoError(t, err)
	assert.NotContains(t, strings.Join(e.ev.all(), " "), "release:")
}

func TestALaunchTheChannelRefusesMakesNothing(t *testing.T) {
	for name, setup := range map[string]func(*fakeAnswerer){
		"not its user's channel": func(a *fakeAnswerer) { a.mayErr = errors.New("channel is bob's") },
		"has an agent":           func(a *fakeAnswerer) { a.held["chat"] = "bee" },
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, map[string]string{"researcher": launchYAML})
			a := answering(e)
			setup(a)
			_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "tmp-a", Channel: "chat", Requester: access.Operator})
			require.ErrorIs(t, err, ErrBadRequest)
			assert.Empty(t, dirs(t, e.prov.Root), "refused before anything is made")
			assert.Empty(t, e.spawned())
			assert.Empty(t, e.channels.bound)
		})
	}
}

func TestATakeOverIsPassedOn(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	a := answering(e)
	a.held["chat"] = "bee"
	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "tmp-a", Channel: "chat", TakeOver: true, Requester: access.Operator})
	require.NoError(t, err)
	assert.Contains(t, e.ev.all(), "answer:chat:tmp-a:true")
	assert.Equal(t, "tmp-a", a.held["chat"])
}

func TestAnAnswerThatFailsTakesTheLaunchBack(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	a := answering(e)
	a.answerErr = errors.New("disk full")
	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "tmp-a", Channel: "chat", Requester: access.Operator})
	require.ErrorContains(t, err, "disk full")
	assert.Empty(t, dirs(t, e.prov.Root))
	assert.Empty(t, e.spawned())
	assert.Empty(t, e.channels.bound)
	assert.NotContains(t, e.ev.all(), "start:tmp-a")
}

func TestALaunchThatFailsGivesItsChannelBack(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML}, func(e *env) { e.starter.fail = errors.New("no backend") })
	a := answering(e)
	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "tmp-a", Channel: "chat", Requester: access.Operator})
	require.Error(t, err)
	assert.Contains(t, e.ev.all(), "release:chat:tmp-a")
	assert.Empty(t, a.held)
}

func TestOnlyTheOperatorsOwnLaunchAnswers(t *testing.T) {
	cases := map[string]SpawnRequest{
		"an agent's":       {Requester: access.Agent("boss")},
		"a task's one-off": {Requester: access.Operator, OneOff: true},
	}
	for name, req := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, map[string]string{"researcher": launchYAML}, func(e *env) { e.gate.allow = true })
			e.m.Auth = allowAgents{}
			e.m.Carries = carrying("boss", "research")
			a := answering(e)
			req.Profile, req.Name, req.Channel = "researcher", "tmp-a", "chat"
			_, err := e.m.Spawn(context.Background(), req)
			require.NoError(t, err)
			assert.Empty(t, a.held, "output only")
			for _, x := range e.ev.all() {
				assert.NotRegexp(t, `^(may|answer):`, x)
			}
		})
	}
}

// The operator's end without collecting stops, then removes the workdir with
// nothing kept, then unregisters (ADR-0092).
func TestAnEndWithoutCollectingKeepsNothing(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	p := e.spawn(t, "tmp-a")
	require.NoError(t, os.WriteFile(filepath.Join(p.Workdir, "result.txt"), []byte("looked up"), 0o600))

	res, err := e.m.Kill(context.Background(), KillRequest{Name: "tmp-a", Requester: access.Operator, NoCollect: true})
	require.NoError(t, err)

	assert.True(t, res.NotCollected)
	assert.False(t, res.WorkdirKept)
	assert.Empty(t, res.Harvest.ID)
	list, _ := e.store.List(access.Operator)
	assert.Empty(t, list, "nothing was harvested")
	assert.NoDirExists(t, p.Workdir)
	_, ok := e.reg.TempOf("tmp-a")
	assert.False(t, ok)
	assert.Equal(t, []string{"bind:tmp-a:local", "start:tmp-a", "kill:tmp-a", "stop-follow:tmp-a", "unbind:tmp-a"}, e.ev.all())
	require.Len(t, *e.reports, 1)
	assert.Equal(t, "ended without collecting: nothing it made was kept", (*e.reports)[0].text)
}

// Only the operator may end an agent without collecting: an agent access and
// the gate would let kill it still cannot, and nothing is touched.
func TestAgentAndUnknownSubjectCannotEndWithoutCollecting(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML}, func(e *env) { e.gate.allow = true })
	e.m.Auth = allowAgents{}
	p := e.spawn(t, "tmp-a")

	for _, who := range []access.Subject{access.Agent("boss"), {}} {
		_, err := e.m.Kill(context.Background(), KillRequest{Name: "tmp-a", Requester: who, NoCollect: true})
		require.ErrorIs(t, err, ErrDenied, "%v", who)
	}
	assert.Empty(t, e.gate.got)
	assert.NotContains(t, e.ev.all(), "kill:tmp-a")
	assert.DirExists(t, p.Workdir)
	_, ok := e.reg.TempOf("tmp-a")
	assert.True(t, ok)
}

// A workdir an end without collecting cannot remove is kept, and said to be.
func TestAnEndWithoutCollectingKeepsAWorkdirItCannotRemove(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can remove anything")
	}
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	p := e.spawn(t, "tmp-a")
	locked := filepath.Join(p.Workdir, "locked")
	require.NoError(t, os.Mkdir(locked, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(locked, "f"), nil, 0o600))
	require.NoError(t, os.Chmod(locked, 0o500))
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })

	res, err := e.m.Kill(context.Background(), KillRequest{Name: "tmp-a", Requester: access.Operator, NoCollect: true})
	require.NoError(t, err)
	assert.True(t, res.NotCollected)
	assert.True(t, res.WorkdirKept)
	assert.DirExists(t, p.Workdir)
	require.Len(t, *e.reports, 1)
	assert.Contains(t, (*e.reports)[0].text, "the workdir was kept at "+p.Workdir)
	left, err := e.m.Left(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []Left{{Name: "tmp-a", Reason: ReasonRemovalFailed}}, left)
	require.NoError(t, os.Chmod(locked, 0o700))
	_, err = e.m.Kill(t.Context(), KillRequest{Name: "tmp-a", Requester: access.Operator, NoCollect: true})
	require.NoError(t, err)
	assert.NoFileExists(t, e.m.keptPath("tmp-a"))
	assert.NoDirExists(t, p.Workdir)
}

func TestOnlyTheOperatorGivesAnAgentATagCarryingAuto(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML}, func(e *env) { e.gate.allow = true })
	e.m.Auth = allowAgents{}
	e.m.Carries = carrying("boss", "research", "fast", "slow")
	e.m.Loosens = func(tags []string) (string, bool) {
		for _, t := range tags {
			if t == "fast" {
				return t, true
			}
		}
		return "", false
	}

	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "a", Tags: []string{"fast"}, Requester: access.Agent("boss")})
	require.ErrorIs(t, err, ErrBadRequest)
	assert.Contains(t, err.Error(), `tag "fast" carries auto or skip mode`)

	_, err = e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "a", Tags: []string{"slow"}, Requester: access.Agent("boss")})
	require.NoError(t, err, "a tag that only narrows is the launcher's to give")
	_, err = e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "b", Tags: []string{"fast"}, Requester: access.Operator})
	require.NoError(t, err, "the operator's")

	e.m.Loosens = func(tags []string) (string, bool) { return "research", slices.Contains(tags, "research") }
	_, err = e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "c", Tags: []string{"research"}, Requester: access.Agent("boss")})
	require.ErrorIs(t, err, ErrBadRequest, "a profile's own tag is given by its launcher too")
}

func TestOnlyTheOperatorLaunchesAnAgentInAutoMode(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML}, func(e *env) { e.gate.allow = true })
	e.m.Auth = allowAgents{}
	e.m.Carries = carrying("boss", "research")
	ctx := context.Background()

	_, err := e.m.Spawn(ctx, SpawnRequest{Profile: "researcher", Name: "a", Mode: core.ModeAuto, Requester: access.Agent("boss")})
	require.ErrorIs(t, err, ErrBadRequest)
	assert.Contains(t, err.Error(), "only the operator launches an agent in auto mode")
	_, err = e.m.Spawn(ctx, SpawnRequest{Profile: "researcher", Name: "a", Mode: core.ModeSkip, Requester: access.Agent("boss")})
	require.ErrorIs(t, err, ErrBadRequest)
	assert.Contains(t, err.Error(), "only the operator launches an agent in skip mode")
	_, err = e.m.Spawn(ctx, SpawnRequest{Profile: "researcher", Name: "a", Mode: "yolo", Requester: access.Operator})
	require.ErrorIs(t, err, ErrBadRequest)

	p, err := e.m.Spawn(ctx, SpawnRequest{Profile: "researcher", Name: "a", Mode: core.ModePlan, Requester: access.Agent("boss")})
	require.NoError(t, err, "a mode that only narrows is the launcher's to give")
	assert.Equal(t, core.ModePlan, p.Mode)
	p, err = e.m.Spawn(ctx, SpawnRequest{Profile: "researcher", Name: "b", Mode: core.ModeAuto, Requester: access.Operator})
	require.NoError(t, err, "the operator's")
	assert.Equal(t, core.ModeAuto, p.Mode)
	p, err = e.m.Spawn(ctx, SpawnRequest{Profile: "researcher", Name: "c", Requester: access.Operator})
	require.NoError(t, err)
	assert.Equal(t, core.Mode(""), p.Mode, "none asked sets none")
}

// reviewRepo is a repository whose only commit with pr.txt is a pull
// request's head, on no branch, as a code host serves a fork's; and a profile
// that clones it.
func reviewRepo(t *testing.T) (repo, profileBody string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	repo = t.TempDir()
	git := func(args ...string) {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput()
		require.NoError(t, err, string(out))
	}
	git("init", "-q", "-b", "main")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "README.md"), []byte("main"), 0o600))
	git("add", ".")
	git("commit", "-q", "-m", "one")
	git("checkout", "-q", "-b", "fork")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "pr.txt"), []byte("the change"), 0o600))
	git("add", ".")
	git("commit", "-q", "-m", "the pull request")
	git("update-ref", "refs/pull/7/head", "HEAD")
	git("checkout", "-q", "main")
	git("branch", "-q", "-D", "fork")
	body := strings.Replace(launchYAML, "name: researcher", "name: reviewer", 1)
	body = strings.Replace(body, "workdir:\n  files:\n    README.md: hello\n", "workdir:\n  git:\n    url: "+repo+"\n    dir: repo\n", 1)
	return repo, body
}

func TestALaunchChecksOutARefOfItsLaunchProfilesRepository(t *testing.T) {
	_, body := reviewRepo(t)
	nodir := strings.Replace(strings.Replace(body, "    dir: repo\n", "", 1), "name: reviewer", "name: nodir", 1)
	e := newEnv(t, map[string]string{"reviewer": body, "researcher": launchYAML, "nodir": nodir}, func(e *env) { e.prov.AllowLocal = true; e.gate.allow = true })
	e.m.Auth = allowAgents{}
	e.m.Carries = carrying("boss", "research")
	ctx := context.Background()

	p, err := e.m.Spawn(ctx, SpawnRequest{Profile: "reviewer", Name: "r1", Checkout: "pull/7/head", Requester: access.Operator})
	require.NoError(t, err)
	assert.FileExists(t, filepath.Join(p.Workdir, "repo", "pr.txt"), "the pull request's head, not the profile's branch, in the profile's dir")
	view, ok := e.reg.TempOf("r1")
	require.True(t, ok)
	assert.Equal(t, "pull/7/head", view.Info.Checkout)
	assert.True(t, view.Info.Fresh)

	p, err = e.m.Spawn(ctx, SpawnRequest{Profile: "reviewer", Name: "r2", Requester: access.Operator})
	require.NoError(t, err)
	assert.NoFileExists(t, filepath.Join(p.Workdir, "repo", "pr.txt"), "none asked is the profile's own")
	assert.FileExists(t, filepath.Join(p.Workdir, "repo", "README.md"))

	_, err = e.m.Spawn(ctx, SpawnRequest{Profile: "reviewer", Name: "r3", Checkout: "pull/7/head", Requester: access.Agent("boss")})
	require.NoError(t, err)
	require.NotEmpty(t, e.gate.got)
	assert.Contains(t, string(e.gate.got[len(e.gate.got)-1].Input), `"checkout":"pull/7/head"`, "the gate is shown what an agent's launch checks out")

	res, err := e.m.Kill(ctx, KillRequest{Name: "r1", Requester: access.Operator})
	require.NoError(t, err)
	assert.Equal(t, "pull/7/head", res.Harvest.Checkout, "its harvest records what it checked out")

	for why, req := range map[string]SpawnRequest{
		"a ref that is a refspec":   {Profile: "reviewer", Name: "x1", Checkout: "a:b"},
		"a ref that is an option":   {Profile: "reviewer", Name: "x2", Checkout: "--upload-pack=x"},
		"a profile with no git":     {Profile: "researcher", Name: "x3", Checkout: "main"},
		"a seed with the checkout":  {Profile: "reviewer", Name: "x4", Checkout: "main", Seed: SeedLatest},
		"a profile with no git dir": {Profile: "nodir", Name: "x5", Checkout: "main"},
	} {
		req.Requester = access.Operator
		_, err := e.m.Spawn(ctx, req)
		assert.ErrorIs(t, err, ErrBadRequest, why)
		if req.Seed != "" {
			assert.ErrorContains(t, err, "a seed and a checkout can't go together", why)
		}
		_, ok := e.reg.TempOf(req.Name)
		assert.False(t, ok, why)
	}
}

func TestABrokenLaunchProfileFileDoesNotStopASpawnFromAnother(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML, "broken": "name: broken\nprofile: {}\n"})
	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Requester: access.Operator})
	require.NoError(t, err)

	_, err = e.m.Spawn(context.Background(), SpawnRequest{Profile: "broken", Requester: access.Operator})
	require.ErrorIs(t, err, ErrNoProfile)
	assert.Contains(t, err.Error(), "broken.yaml", "the operator is told which file was left out")

	e.m.Auth = allowAgents{}
	_, err = e.m.Spawn(context.Background(), SpawnRequest{Profile: "broken", Name: "a", Requester: access.Agent("boss")})
	require.ErrorIs(t, err, ErrNotFound)
	assert.NotContains(t, err.Error(), "broken.yaml", "nor is anyone else")
}

func TestSpawnRechecksAfterProvisioning(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	checks := 0
	e.m.Check = func(p core.Profile) error {
		checks++
		if checks == 1 {
			require.NoDirExists(t, p.Workdir)
			return nil
		}
		require.FileExists(t, filepath.Join(p.Workdir, "README.md"))
		return ErrDenied
	}
	_, err := e.m.Spawn(t.Context(), SpawnRequest{Profile: "researcher", Name: "test", Requester: access.Operator})
	require.ErrorIs(t, err, ErrBadRequest)
	require.Equal(t, 2, checks)
	require.NoDirExists(t, e.prov.Dir("test"))
	require.Empty(t, e.spawned())
	require.Empty(t, e.ev.all())
}

func TestKillKeepsTheTranscriptWhetherItIsAFileOrADirectoryOfSessions(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "direct.jsonl")
	require.NoError(t, os.WriteFile(file, []byte("direct\n"), 0o600))
	sessions := filepath.Join(dir, "sessions")
	require.NoError(t, os.MkdirAll(sessions, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(sessions, "session.jsonl"), []byte("located\n"), 0o600))

	for name, tc := range map[string]struct{ path, want string }{
		"a file":                  {file, "direct\n"},
		"a directory of sessions": {sessions, "located\n"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, map[string]string{"researcher": launchYAML})
			e.spawn(t, "tmp-a")
			e.m.Transcript = func(_ core.Profile, path string) (string, error) { return mirror.LocateFor(path, nil) }
			res, err := e.m.Kill(context.Background(), KillRequest{Name: "tmp-a", Requester: access.Operator, Transcript: tc.path})
			require.NoError(t, err)
			require.NoError(t, res.TranscriptErr)
			got, err := e.store.ReadTranscript(access.Operator, res.Harvest.ID)
			require.NoError(t, err)
			assert.Equal(t, tc.want, string(got))
		})
	}
}

func TestKillSaysWhenTheTranscriptCouldNotBeKept(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.spawn(t, "tmp-a")
	e.m.Transcript = func(_ core.Profile, path string) (string, error) { return mirror.LocateFor(path, nil) }
	res, err := e.m.Kill(context.Background(), KillRequest{Name: "tmp-a", Requester: access.Operator, Transcript: filepath.Join(t.TempDir(), "missing")})
	require.NoError(t, err, "a transcript that is not kept does not stop the kill")
	require.Error(t, res.TranscriptErr)
	_, err = e.store.ReadTranscript(access.Operator, res.Harvest.ID)
	assert.ErrorIs(t, err, harvest.ErrNotFound)
	_, ok := e.reg.TempOf("tmp-a")
	assert.False(t, ok)
}

// TestSpawnRefusesATagTheRegistryDoesNotDefine pins ADR-0136: a requested tag
// absent from the node configuration's tags registry is refused by name,
// before any agent is made.
func TestSpawnRefusesATagTheRegistryDoesNotDefine(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML}, func(e *env) { e.gate.allow = true })
	e.m.Undefined = func(tags []string) (string, bool) {
		for _, tag := range tags {
			if tag != "reports" {
				return tag, true
			}
		}
		return "", false
	}
	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "a", Tags: []string{"reprots"}, Requester: access.Operator})
	require.ErrorIs(t, err, ErrBadRequest)
	assert.ErrorContains(t, err, `undefined tag "reprots" in node configuration`)
	assert.Empty(t, e.listed(), "no agent was made")

	// a tag used by another agent must also be registered
	_, err = e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "a", Tags: []string{"research"}, Requester: access.Operator})
	require.ErrorIs(t, err, ErrBadRequest)
	assert.ErrorContains(t, err, `undefined tag "research" in node configuration`)

	_, err = e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "a", Tags: []string{"reports"}, Requester: access.Operator})
	require.NoError(t, err)
}

// A launch is given the profile's name as a tag, and what the tags add is
// asked of the node with it (#914).
func TestALaunchCarriesTheProfileNameTagAndAsksWhatTheTagsAdd(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	var got []string
	e.m.Launch = func(_ string, tags []string) launch.Extra {
		got = tags
		return launch.Extra{Tools: []string{"Grep"}}
	}
	e.m.Auth = access.Matrix{Grants: grantsOf{agentTag(access.Operator, "research")}}
	p, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "a", Tags: []string{"research"}, Requester: access.Operator})
	require.NoError(t, err)
	assert.Equal(t, []string{"research", "researcher"}, p.Tags)
	assert.Equal(t, []string{"research", "researcher"}, got)
}

func TestAnUndefinedRequestedTagIsStillRefusedAndTheProfileTagNeedsNoDefinition(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.m.Undefined = func(tags []string) (string, bool) {
		for _, tag := range tags {
			if tag != "research" {
				return tag, true
			}
		}
		return "", false
	}
	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "a", Tags: []string{"reprots"}, Requester: access.Operator})
	assert.ErrorContains(t, err, `undefined tag "reprots"`)
	p, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "b", Tags: []string{"research"}, Requester: access.Operator})
	require.NoError(t, err)
	assert.Equal(t, []string{"research", "researcher"}, p.Tags, "the profile's own tag is not one the caller named")
}

func TestLaunchChecksTagAgainstOwner(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.m.TagPolicy = access.TagPolicy{
		Person:    func(name string) (bool, []string) { return name == "alice", []string{"node"} },
		AdminOnly: func(tag string) bool { return tag == "node" },
	}
	req := SpawnRequest{Profile: "researcher", Name: "a", Requester: access.Operator, User: "carol", Tags: []string{"node"}}
	for _, req.OneOff = range []bool{false, true} {
		_, err := e.m.Spawn(t.Context(), req)
		require.ErrorContains(t, err, "requires an admin owner")
	}
	req.OneOff = false
	req.User, req.Requester = "", access.Person("carol")
	req.Tags = []string{"ordinary"}
	_, err := e.m.Spawn(t.Context(), req)
	require.ErrorIs(t, err, ErrNotFound)
	req.User, req.Requester = "carol", access.Operator
	_, err = e.m.Spawn(t.Context(), req)
	require.NoError(t, err)
	req.User, req.Name, req.Tags = "alice", "b", []string{"node"}
	_, err = e.m.Spawn(t.Context(), req)
	require.NoError(t, err)
}

// The listing carries the stale mark of the same registration as the rest of
// its row, so a row read before the agent is removed still says it was stale
// (#1142).
func TestTheListingCarriesEachAgentsStaleMark(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.spawn(t, "bee")
	e.reg.MarkStale("bee")
	rows := e.listed()
	require.Len(t, rows, 1)
	require.NoError(t, e.reg.Remove("bee"))
	assert.True(t, rows[0].Stale, "the row keeps the mark it was read with")
	for _, s := range e.m.List() {
		assert.False(t, s.Stale, "boss was never marked")
	}
}

func TestOwnerControlsAgentAndReadsHarvestAfterKill(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	tags := []string{"night"}
	owner := access.Person("carol")
	other := access.Person("alice")
	e.m.TagPolicy.Person = func(string) (bool, []string) { return false, tags }
	auth := access.Matrix{Policy: e.m.TagPolicy, AgentUser: func(name string) string { p, _, _ := e.reg.Lookup(name); return p.User }}
	e.m.Auth = auth
	e.m.Harvests = harvest.New(t.TempDir(), auth)
	p, err := e.m.Spawn(t.Context(), SpawnRequest{Profile: "researcher", Name: "a", Tags: tags, Requester: owner})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(p.Workdir, "result"), []byte("output"), 0600))
	_, err = e.m.Collect(t.Context(), "a", other)
	require.ErrorIs(t, err, ErrNotFound)
	_, err = e.m.Kill(t.Context(), KillRequest{Name: "a", Requester: other})
	require.ErrorIs(t, err, ErrNotFound)
	_, err = e.m.Collect(t.Context(), "a", owner)
	require.NoError(t, err)
	k, err := e.m.Kill(t.Context(), KillRequest{Name: "a", Requester: owner})
	require.NoError(t, err)
	read := func(who access.Subject) error {
		data, err := e.m.Harvests.Read(who, k.Harvest.ID, "result")
		if err == nil {
			require.Equal(t, "output", string(data))
		}
		return err
	}
	require.NoError(t, read(owner))
	require.ErrorIs(t, read(other), harvest.ErrNotFound)
	tags = nil
	require.NoError(t, read(owner))
}

func TestOwnerKillWithoutCollecting(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	p := e.spawn(t, "tmp-a")
	require.NotEmpty(t, p.User)
	e.m.Auth = access.Matrix{AgentUser: func(string) string { return p.User }, Policy: access.TagPolicy{Person: func(string) (bool, []string) { return false, p.Tags }}}
	req := KillRequest{Requester: access.Person("other"), NoCollect: true}
	for _, name := range []string{"tmp-a", "missing"} {
		req.Name = name
		_, err := e.m.Kill(t.Context(), req)
		require.Equal(t, ErrNotFound, err)
	}
	res, err := e.m.Kill(t.Context(), KillRequest{Name: p.Name, Requester: access.Person(p.User), NoCollect: true})
	require.NoError(t, err)
	require.True(t, res.NotCollected)
	require.NoDirExists(t, p.Workdir)
	list, err := e.store.List(access.Operator)
	require.NoError(t, err)
	require.Empty(t, list)
}

func TestUnwritableWorkdirRootStillReportsRemovalFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can remove anything")
	}
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	p := e.spawn(t, "tmp-a")
	require.NoError(t, os.Chmod(e.prov.Root, 0o500))
	defer func() { _ = os.Chmod(e.prov.Root, 0o700) }()
	res, err := e.m.Kill(t.Context(), KillRequest{Name: "tmp-a", Requester: access.Operator})
	require.NoError(t, err)
	require.True(t, res.Harvest.Complete)
	assert.DirExists(t, p.Workdir)
	left, err := e.m.Left(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []Left{{Name: "tmp-a", Reason: ReasonRemovalFailed}}, left)
}
