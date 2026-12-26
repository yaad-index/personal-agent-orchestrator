package temp

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/harvest"
	"github.com/yaad-index/personal-agent-orchestrator/internal/workdir"
)

// leftover makes the workdir a temporary agent named name left behind, holding
// one file the agent wrote.
func leftover(t *testing.T, e *env, name string) string {
	t.Helper()
	dir := e.prov.Dir(name)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("work from before the restart"), 0o600))
	return dir
}

func liveSessions(names ...string) func(context.Context) ([]string, error) {
	return func(context.Context) ([]string, error) { return names, nil }
}

func TestANameARestartLeftAWorkdirForIsSpawnedAgainAfterItIsHarvested(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.m.Sessions = liveSessions("boss")
	leftover(t, e, "test")

	p := e.spawn(t, "test")
	assert.FileExists(t, filepath.Join(p.Workdir, "README.md"), "a fresh workdir")
	assert.NoFileExists(t, filepath.Join(p.Workdir, "notes.txt"), "never the one left behind")

	hs, err := e.store.List(access.Operator)
	require.NoError(t, err)
	require.Len(t, hs, 1, "what was left was harvested first")
	assert.Equal(t, "test", hs[0].Agent)
	assert.True(t, hs[0].Complete)
	assert.Empty(t, hs[0].Tags, "its tags went with the old process: the operator's alone to read")
	got, err := e.store.Read(access.Operator, hs[0].ID, "notes.txt")
	require.NoError(t, err)
	assert.Equal(t, "work from before the restart", string(got))
}

func TestAWorkdirASessionStillRunsInIsNotReclaimed(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.m.Sessions = liveSessions("test")
	dir := leftover(t, e, "test")

	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "test", Requester: access.Operator})
	require.ErrorIs(t, err, ErrSessionLives)
	assert.FileExists(t, filepath.Join(dir, "notes.txt"), "left as it is")
	hs, err := e.store.List(access.Operator)
	require.NoError(t, err)
	assert.Empty(t, hs, "and not harvested")
	_, _, known := e.reg.Lookup("test")
	assert.False(t, known, "nothing was registered")
}

func TestAKnownAgentsWorkdirIsNeverReclaimed(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.spawn(t, "tmp-a")
	reclaimed, err := e.m.reclaim(context.Background(), "tmp-a")
	require.NoError(t, err)
	assert.False(t, reclaimed, "a live temporary agent's")
	require.NoError(t, e.reg.Add(core.Profile{Name: "conf"}))
	leftover(t, e, "conf")
	reclaimed, err = e.m.reclaim(context.Background(), "conf")
	require.NoError(t, err)
	assert.False(t, reclaimed, "a configured agent's")
	assert.FileExists(t, filepath.Join(e.prov.Dir("conf"), "notes.txt"))
}

func TestAWorkdirHarvestedOnlyInPartIsKept(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.m.Harvests = harvest.New(filepath.Join(t.TempDir(), "h"), nil, harvest.WithLimits(1, 4))
	dir := leftover(t, e, "test")

	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "test", Requester: access.Operator})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "harvested only in part")
	assert.ErrorIs(t, err, workdir.ErrExists, "the workdir is still there")
	assert.FileExists(t, filepath.Join(dir, "notes.txt"), "kept, so nothing is lost")
}

func TestAtStartEveryWorkdirNoAgentOrSessionHoldsIsReclaimed(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.m.Sessions = liveSessions("busy")
	leftover(t, e, "gone")
	leftover(t, e, "busy")
	e.spawn(t, "alive")
	require.NoError(t, os.WriteFile(filepath.Join(e.prov.Root, "stray-file"), nil, 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(e.prov.Root, "Not-A-Name"), 0o700))

	e.m.ReclaimOrphans(context.Background())
	assert.ElementsMatch(t, []string{"busy", "alive", "stray-file", "Not-A-Name"}, dirs(t, e.prov.Root),
		"only the one no agent and no session holds is gone; nothing else under the root is touched")
	hs, err := e.store.List(access.Operator)
	require.NoError(t, err)
	require.Len(t, hs, 1)
	assert.Equal(t, "gone", hs[0].Agent)
}

func TestAtStartANodeWithNoWorkdirsHasNothingToReclaim(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.m.ReclaimOrphans(context.Background())
	assert.Empty(t, dirs(t, e.prov.Root))
}

// sessions is a multiplexer's live sessions, which the fake plane's kill ends.
type sessions struct{ live map[string]bool }

func (s *sessions) list(context.Context) ([]string, error) {
	var out []string
	for n, ok := range s.live {
		if ok {
			out = append(out, n)
		}
	}
	return out, nil
}

func TestTheOperatorEndsATemporaryAgentARestartLeftRunningAndItIsHarvested(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	ss := &sessions{live: map[string]bool{"test": true}}
	e.m.Sessions = ss.list
	e.plane.atKill = func(p core.Profile) { ss.live[p.Name] = false }
	dir := leftover(t, e, "test")

	res, err := e.m.Kill(context.Background(), KillRequest{Name: "test", Requester: access.Operator})
	require.NoError(t, err)
	assert.Contains(t, e.ev.all(), "kill:test", "its session is ended")
	assert.True(t, res.Harvest.Complete)
	assert.False(t, res.WorkdirKept)
	assert.NoDirExists(t, dir, "its workdir is harvested and removed")
	require.NotEmpty(t, *e.reports)
	assert.Equal(t, access.Operator, (*e.reports)[len(*e.reports)-1].who, "the operator is told what was harvested")

	e.spawn(t, "test")
}

func TestOnlyTheOperatorEndsATemporaryAgentARestartLeftAndOnlyOneWithAWorkdir(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	ss := &sessions{live: map[string]bool{"test": true, "stray": true}}
	e.m.Sessions = ss.list
	dir := leftover(t, e, "test")

	_, err := e.m.Kill(context.Background(), KillRequest{Name: "test", Requester: access.Subject{Kind: access.KindAgent, Name: "boss"}})
	require.ErrorIs(t, err, ErrNotFound, "an agent may not: no grant can name it")
	_, err = e.m.Kill(context.Background(), KillRequest{Name: "stray", Requester: access.Operator})
	require.ErrorIs(t, err, ErrNotFound, "a session with no temporary agent's workdir is not one pao spawned")
	assert.NotContains(t, e.ev.all(), "kill:test")
	assert.NotContains(t, e.ev.all(), "kill:stray")
	assert.FileExists(t, filepath.Join(dir, "notes.txt"))
}

func TestTheOperatorsKillClearsAWorkdirWhoseSessionIsAlreadyGone(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.m.Sessions = liveSessions()
	dir := leftover(t, e, "test")
	res, err := e.m.Kill(context.Background(), KillRequest{Name: "test", Requester: access.Operator})
	require.NoError(t, err)
	assert.NotContains(t, e.ev.all(), "kill:test", "no session to end")
	assert.True(t, res.Harvest.Complete)
	assert.NoDirExists(t, dir)
}

func TestTheTemporaryAgentsARestartLeftAreListedWithWhetherTheyRun(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.m.Sessions = liveSessions("busy")
	leftover(t, e, "gone")
	leftover(t, e, "busy")
	e.spawn(t, "alive")
	left, err := e.m.Left(context.Background())
	require.NoError(t, err)
	assert.ElementsMatch(t, []Left{{Name: "gone", Collectable: true}, {Name: "busy", Running: true, Reason: ReasonNoRecord, Collectable: true}}, left, "not a known agent's")
}

// The operator may end an agent a restart left without collecting it: its
// session is stopped and its workdir removed, with nothing kept (ADR-0092).
func TestTheOperatorEndsALeftAgentWithoutCollecting(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.m.Sessions = liveSessions("test")
	dir := leftover(t, e, "test")

	_, err := e.m.Kill(context.Background(), KillRequest{Name: "test", Requester: access.Agent("boss"), NoCollect: true})
	require.ErrorIs(t, err, ErrDenied)
	assert.DirExists(t, dir)

	res, err := e.m.Kill(context.Background(), KillRequest{Name: "test", Requester: access.Operator, NoCollect: true})
	require.NoError(t, err)
	assert.True(t, res.NotCollected)
	assert.False(t, res.WorkdirKept)
	assert.Contains(t, e.ev.all(), "kill:test")
	assert.NoDirExists(t, dir)
	list, _ := e.store.List(access.Operator)
	assert.Empty(t, list, "nothing was harvested")
	require.Len(t, *e.reports, 1)
	assert.Equal(t, "ended without collecting: nothing it made was kept", (*e.reports)[0].text)
}

func TestRefusedSpawnPreservesPriorWorkdir(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	dir := leftover(t, e, "test")
	e.m.Check = func(p core.Profile) error {
		require.Equal(t, "carol", p.User)
		require.NotContains(t, p.Tags, "carol")
		require.Contains(t, p.Tags, "project")
		require.Equal(t, dir, p.Workdir)
		require.Equal(t, core.ModeAuto, p.Mode)
		return ErrDenied
	}
	_, err := e.m.Spawn(t.Context(), SpawnRequest{Profile: "researcher", Name: "test", User: "carol", Tags: []string{"project"}, Mode: core.ModeAuto, Requester: access.Operator})
	require.ErrorIs(t, err, ErrBadRequest)
	data, err := os.ReadFile(filepath.Join(dir, "notes.txt"))
	require.NoError(t, err)
	require.Equal(t, "work from before the restart", string(data))
	list, err := e.store.List(access.Operator)
	require.NoError(t, err)
	require.Empty(t, list)
	require.Empty(t, e.ev.all())
}

// A session found at start that pao could not take back is listed, whether or
// not it has a workdir of pao's, and the operator ends it from the list.
func TestASessionARestartCouldNotTakeBackIsListedAndEnded(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	ss := &sessions{live: map[string]bool{"stray": true, "boss": true}}
	e.m.Sessions = ss.list
	e.m.Leave(map[string]string{"stray": ReasonNoRecord, "boss": ReasonNotVerified})

	left, err := e.m.Left(context.Background())
	require.NoError(t, err)
	assert.ElementsMatch(t, []Left{
		{Name: "stray", Running: true, Reason: ReasonNoRecord},
		{Name: "boss", Running: true, Reason: ReasonNotVerified},
	}, left, "a known agent's old session is listed with the reason it was left")

	res, err := e.m.Kill(context.Background(), KillRequest{Name: "stray", Requester: access.Operator})
	require.NoError(t, err)
	assert.Contains(t, e.ev.all(), "kill:stray")
	assert.True(t, res.NotCollected, "it had no workdir of pao's to collect")
	ss.live["stray"] = false

	_, err = e.m.Kill(context.Background(), KillRequest{Name: "stray", Requester: access.Operator})
	require.ErrorIs(t, err, ErrNotFound, "ended, it is no longer one pao may end")

	_, err = e.m.Kill(context.Background(), KillRequest{Name: "boss", Requester: access.Operator, NoCollect: true})
	require.NoError(t, err)
	assert.Contains(t, e.ev.all(), "kill:boss")
	_, _, ok := e.reg.Lookup("boss")
	assert.True(t, ok, "the agent stays registered, to start again with its current profile")
	ss.live["boss"] = false

	left, err = e.m.Left(context.Background())
	require.NoError(t, err)
	assert.Empty(t, left)
}

// A left session of a registered agent that has been started again is the
// agent's own, not a leftover.
func TestARunningAgentIsNotListedAsLeft(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.m.Sessions = liveSessions("boss")
	e.m.Leave(map[string]string{"boss": ReasonNotVerified})
	require.NoError(t, e.reg.SetState("boss", core.Running))
	left, err := e.m.Left(context.Background())
	require.NoError(t, err)
	assert.Empty(t, left)
}

// A leftover is not acted on once its agent runs again, even when the list was
// not refreshed in between: the session then is a new one, not the one left.
func TestAStaleLeftoverIsNotKilledAfterTheAgentRuns(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	ss := &sessions{live: map[string]bool{"boss": true}}
	e.m.Sessions = ss.list
	e.m.Leave(map[string]string{"boss": ReasonNotVerified})
	require.NoError(t, e.reg.SetState("boss", core.Running))

	_, err := e.m.Kill(context.Background(), KillRequest{Name: "boss", Requester: access.Operator})
	require.ErrorIs(t, err, ErrNotFound)
	assert.NotContains(t, e.ev.all(), "kill:boss")
	assert.NotContains(t, e.ev.all(), "stop-follow:boss")
}

// The directory a configured agent's old session worked in cannot be
// established, so ending it with a harvest is refused, and the session is left
// as it was; the current profile's directory is never harvested in its place.
func TestALeftConfiguredSessionIsNotHarvestedFromTheCurrentWorkdir(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	ss := &sessions{live: map[string]bool{"boss": true}}
	e.m.Sessions = ss.list
	e.m.Leave(map[string]string{"boss": ReasonNotVerified})

	left, err := e.m.Left(context.Background())
	require.NoError(t, err)
	require.Len(t, left, 1)
	assert.False(t, left[0].Collectable)

	_, err = e.m.Kill(context.Background(), KillRequest{Name: "boss", Requester: access.Operator})
	require.ErrorIs(t, err, ErrCollectUnavailable)
	assert.NotContains(t, e.ev.all(), "kill:boss", "the session is not touched")
	list, err := e.store.List(access.Operator)
	require.NoError(t, err)
	assert.Empty(t, list, "nothing is harvested")

	res, err := e.m.Kill(context.Background(), KillRequest{Name: "boss", Requester: access.Operator, NoCollect: true})
	require.NoError(t, err)
	assert.True(t, res.NotCollected)
	assert.True(t, res.WorkdirRetained, "its directory is left on purpose")
	assert.False(t, res.WorkdirKept, "and was not a failed removal")
}

// An authorized owner, past access and the gate, ends a configured agent's
// left session without collecting, though that end is the operator's alone for
// a temporary workdir. The directory is left in place, and the report says so
// rather than naming a removal failure or a path.
func TestAnOwnerEndsALeftConfiguredSessionWithoutCollecting(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML}, func(e *env) { e.gate.allow = true })
	e.m.Auth = allowAgents{}
	ss := &sessions{live: map[string]bool{"boss": true}}
	e.m.Sessions = ss.list
	e.m.Leave(map[string]string{"boss": ReasonNotVerified})

	_, err := e.m.Kill(context.Background(), KillRequest{Name: "boss", Requester: access.Agent("boss")})
	require.ErrorIs(t, err, ErrCollectUnavailable)

	res, err := e.m.Kill(context.Background(), KillRequest{Name: "boss", Requester: access.Agent("boss"), NoCollect: true})
	require.NoError(t, err)
	assert.True(t, res.NotCollected)
	assert.True(t, res.WorkdirRetained)
	assert.False(t, res.WorkdirKept)
	assert.Contains(t, e.ev.all(), "kill:boss")

	require.NotNil(t, e.reports)
	got := (*e.reports)[len(*e.reports)-1].text
	assert.Contains(t, got, "left in place")
	assert.NotContains(t, got, "kept at")
}
