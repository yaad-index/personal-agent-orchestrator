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
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/workdir"
)

// leftover makes the workdir an agent named name left behind, holding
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
	assert.False(t, reclaimed, "a live agent's")
	require.NoError(t, e.reg.AddTemp(core.Profile{Name: "kept"}, registry.TempInfo{Profile: "researcher"}))
	leftover(t, e, "kept")
	reclaimed, err = e.m.reclaim(context.Background(), "kept")
	require.NoError(t, err)
	assert.False(t, reclaimed, "a stopped registered agent's")
	assert.FileExists(t, filepath.Join(e.prov.Dir("kept"), "notes.txt"))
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

func TestTheOperatorEndsAnAgentARestartLeftRunningAndItIsHarvested(t *testing.T) {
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

func TestOnlyTheOperatorEndsAnAgentARestartLeftAndOnlyOneWithAWorkdir(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	ss := &sessions{live: map[string]bool{"test": true, "stray": true}}
	e.m.Sessions = ss.list
	dir := leftover(t, e, "test")

	_, err := e.m.Kill(context.Background(), KillRequest{Name: "test", Requester: access.Subject{Kind: access.KindAgent, Name: "boss"}})
	require.ErrorIs(t, err, ErrNotFound, "an agent may not: no grant can name it")
	_, err = e.m.Kill(context.Background(), KillRequest{Name: "stray", Requester: access.Operator})
	require.ErrorIs(t, err, ErrNotFound, "a session with no agent's workdir is not one pao spawned")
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

func TestTheAgentsARestartLeftAreListedWithWhetherTheyRun(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.m.Sessions = liveSessions("busy")
	leftover(t, e, "gone")
	leftover(t, e, "busy")
	e.spawn(t, "alive")
	left, err := e.m.Left(context.Background())
	require.NoError(t, err)
	assert.ElementsMatch(t, []Left{{Name: "gone"}, {Name: "busy", Running: true, Reason: ReasonNoRecord}}, left, "not a known agent's")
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

	res, err = e.m.Kill(context.Background(), KillRequest{Name: "boss", Requester: access.Operator})
	require.NoError(t, err)
	assert.Contains(t, e.ev.all(), "kill:boss")
	assert.False(t, res.NotCollected, "a registered agent's session is ended like any kill, with a harvest")
	_, _, ok := e.reg.Lookup("boss")
	assert.False(t, ok, "and the agent is gone")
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

// A registered agent whose left session could not be verified is ended like
// any agent: its session is stopped and its work harvested, and whoever may
// kill it, its owner included, may end it.
func TestAnOwnerEndsALeftSessionOfARegisteredAgentWithAHarvest(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML}, func(e *env) { e.gate.allow = true })
	e.m.Auth = allowAgents{}
	ss := &sessions{live: map[string]bool{"boss": true}}
	e.m.Sessions = ss.list
	e.plane.atKill = func(p core.Profile) { ss.live[p.Name] = false }
	e.m.Leave(map[string]string{"boss": ReasonNotVerified})

	_, err := e.m.Kill(context.Background(), KillRequest{Name: "boss", Requester: access.Agent("boss"), NoCollect: true})
	require.Error(t, err, "ending without collecting is the operator's alone")
	assert.NotContains(t, e.ev.all(), "kill:boss")

	res, err := e.m.Kill(context.Background(), KillRequest{Name: "boss", Requester: access.Agent("boss")})
	require.NoError(t, err)
	assert.False(t, res.NotCollected)
	assert.Contains(t, e.ev.all(), "kill:boss")
	list, err := e.store.List(access.Operator)
	require.NoError(t, err)
	assert.Len(t, list, 1, "its work is harvested")

	left, err := e.m.Left(context.Background())
	require.NoError(t, err)
	assert.Empty(t, left)
}

func TestFailedOrphanHarvestMarksTheDirectoryIncomplete(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.m.Sessions = liveSessions()
	dir := leftover(t, e, "tmp-a")
	e.m.Harvests = harvest.New(filepath.Join(dir, "notes.txt", "store"), nil)
	_, _, err := e.m.reclaimHarvest(context.Background(), "tmp-a")
	require.Error(t, err)
	left, err := e.m.Left(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []Left{{Name: "tmp-a", Reason: ReasonIncomplete}}, left)
}

func TestKeptMarkerClearedOnSpawnOrReclaim(t *testing.T) {
	for _, action := range []string{"spawn", "reclaim"} {
		t.Run(action, func(t *testing.T) {
			e := newEnv(t, map[string]string{"researcher": launchYAML})
			dir := leftover(t, e, "tmp-a")
			e.m.recordKept("tmp-a", ReasonRemovalFailed)
			marker := e.m.keptPath("tmp-a")
			require.FileExists(t, marker)
			if action == "spawn" {
				require.NoError(t, os.Rename(dir, dir+"-moved"))
				e.spawn(t, "tmp-a")
			} else {
				e.m.Sessions = liveSessions()
				_, done, err := e.m.reclaimHarvest(context.Background(), "tmp-a")
				require.NoError(t, err)
				require.True(t, done)
			}
			assert.NoFileExists(t, marker)
		})
	}
}
