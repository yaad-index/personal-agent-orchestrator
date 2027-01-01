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
)

// A spawned agent gets a temp folder of its own, beside its workdir and not
// inside it, recorded on its profile so its TMPDIR points there (#1153).
func TestSpawnGivesTheAgentATempFolderBesideItsWorkdir(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	p := e.spawn(t, "tmp-a")
	want, _ := e.prov.TempDir("tmp-a")
	assert.Equal(t, want, p.TempDir)
	assert.DirExists(t, p.TempDir)
	rel, err := filepath.Rel(p.Workdir, p.TempDir)
	require.NoError(t, err)
	assert.True(t, rel == ".." || filepath.IsAbs(rel) || (len(rel) > 2 && rel[:3] == "../"), "not inside the workdir: %s", rel)
	fi, err := os.Stat(p.TempDir)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), fi.Mode().Perm(), "private to the node user")
	v, ok := e.reg.TempOf("tmp-a")
	require.True(t, ok)
	assert.Equal(t, p.TempDir, v.Profile.TempDir, "registered with it")
}

// A folder a run before left under the name never reaches the new agent.
func TestSpawnStartsWithAnEmptyTempFolder(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	dir, _ := e.prov.TempDir("tmp-a")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "old"), nil, 0o600))
	p := e.spawn(t, "tmp-a")
	assert.Empty(t, dirs(t, p.TempDir))
}

// A folder a session of that name still uses is not emptied under it.
func TestSpawnLeavesATempFolderALiveSessionUses(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.m.Sessions = liveSessions("tmp-a")
	dir, _ := e.prov.TempDir("tmp-a")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "in-use"), nil, 0o600))
	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "tmp-a", Requester: access.Operator})
	require.ErrorIs(t, err, ErrSessionLives)
	assert.FileExists(t, filepath.Join(dir, "in-use"))
	assert.NoDirExists(t, e.prov.Dir("tmp-a"), "the workdir made for the spawn is taken back")
}

// When the node cannot say whether a session still uses the folder, the
// spawn fails with that cause, not as a live session, and keeps the folder.
func TestSpawnReportsAFailedSessionLookup(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.m.Sessions = func(context.Context) ([]string, error) { return nil, assert.AnError }
	dir, _ := e.prov.TempDir("tmp-a")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "in-use"), nil, 0o600))
	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "tmp-a", Requester: access.Operator})
	require.ErrorIs(t, err, assert.AnError)
	assert.NotErrorIs(t, err, ErrSessionLives)
	assert.FileExists(t, filepath.Join(dir, "in-use"))
	assert.NoDirExists(t, e.prov.Dir("tmp-a"), "the workdir made for the spawn is taken back")
}

func TestAFailedLaunchRemovesTheTempFolder(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.starter.fail = assert.AnError
	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "tmp-a", Requester: access.Operator})
	require.Error(t, err)
	dir, _ := e.prov.TempDir("tmp-a")
	assert.NoDirExists(t, dir)
}

// A kill stops the agent with its temp folder in place and removes the
// folder once it ends; the harvest never takes it. That removal comes after
// the harvest is what TestAFailedHarvestKeepsTheTempFolder shows.
func TestKillRemovesTheTempFolderAfterTheHarvest(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	p := e.spawn(t, "tmp-a")
	require.NoError(t, os.WriteFile(filepath.Join(p.TempDir, "scratch.log"), []byte("x"), 0o600))
	// Tools leave read-only trees (Go's module downloads are).
	ro := filepath.Join(p.TempDir, "mod", "pkg")
	require.NoError(t, os.MkdirAll(ro, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(ro, "f.go"), nil, 0o400))
	require.NoError(t, os.Chmod(ro, 0o500))
	require.NoError(t, os.Chmod(filepath.Dir(ro), 0o500))

	var tempAtStop bool
	e.plane.atKill = func(core.Profile) {
		_, err := os.Stat(filepath.Join(p.TempDir, "scratch.log"))
		tempAtStop = err == nil
	}
	res, err := e.m.Kill(context.Background(), KillRequest{Name: "tmp-a", Requester: access.Operator})
	require.NoError(t, err)
	assert.True(t, tempAtStop, "still there when the agent is stopped")
	assert.NoDirExists(t, p.TempDir, "gone once the agent ends")
	_, err = e.store.Read(access.Operator, res.Harvest.ID, "scratch.log")
	assert.Error(t, err, "nothing in the temp folder is harvested")
}

// The temp folder goes even when the workdir is kept for an incomplete
// harvest: nothing in it would be harvested anyway.
func TestKillRemovesTheTempFolderWhenTheWorkdirIsKept(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.m.Harvests = harvest.New(filepath.Join(t.TempDir(), "h"), nil, harvest.WithLimits(1, 1<<20))
	p := e.spawn(t, "tmp-a")
	require.NoError(t, os.WriteFile(filepath.Join(p.Workdir, "second.txt"), []byte("more"), 0o600))
	res, err := e.m.Kill(context.Background(), KillRequest{Name: "tmp-a", Requester: access.Operator})
	require.NoError(t, err)
	assert.True(t, res.WorkdirKept)
	assert.NoDirExists(t, p.TempDir)
}

// A failed harvest keeps everything for the retry, the temp folder too.
func TestAFailedHarvestKeepsTheTempFolder(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	if os.Geteuid() == 0 {
		t.Skip("root can read anything")
	}
	p := e.spawn(t, "tmp-a")
	require.NoError(t, os.WriteFile(filepath.Join(p.Workdir, "locked"), []byte("x"), 0o000))
	_, err := e.m.Kill(context.Background(), KillRequest{Name: "tmp-a", Requester: access.Operator})
	require.Error(t, err)
	assert.DirExists(t, p.TempDir)
}

func TestKillWithoutCollectingRemovesTheTempFolder(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	p := e.spawn(t, "tmp-a")
	_, err := e.m.Kill(context.Background(), KillRequest{Name: "tmp-a", Requester: access.Operator, NoCollect: true})
	require.NoError(t, err)
	assert.NoDirExists(t, p.TempDir)
}

// leftTemp makes the temp folder an agent named name left behind.
func leftTemp(t *testing.T, e *env, name string) string {
	t.Helper()
	dir, ok := e.prov.TempDir(name)
	require.True(t, ok)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "claude-1000"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "claude-1000", "scratch"), nil, 0o600))
	return dir
}

// After a restart, the pass that reclaims left workdirs removes every temp
// folder no agent of the node holds and no session still uses (#1153).
func TestAtStartEveryTempFolderNoAgentOrSessionHoldsIsRemoved(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.m.Sessions = liveSessions("busy")
	leftTemp(t, e, "gone")
	leftover(t, e, "gone-too")
	leftTemp(t, e, "gone-too")
	leftTemp(t, e, "busy")
	leftTemp(t, e, "stopped")
	require.NoError(t, e.reg.AddTemp(core.Profile{Name: "stopped"}, registry.TempInfo{Profile: "researcher"}))
	alive := e.spawn(t, "alive")
	require.NoError(t, os.WriteFile(filepath.Join(e.prov.TempRoot, "stray-file"), nil, 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(e.prov.TempRoot, "Not-A-Name"), 0o700))

	e.m.ReclaimOrphans(context.Background())
	assert.ElementsMatch(t, []string{"busy", "stopped", "alive", "stray-file", "Not-A-Name"}, dirs(t, e.prov.TempRoot),
		"a folder with no agent and no session is gone, its workdir's harvest or not; nothing else is touched")
	assert.DirExists(t, alive.TempDir)
	assert.NoDirExists(t, e.prov.Dir("gone-too"))
}

// The operator's kill of an agent a restart left removes its temp folder with
// its workdir, collected or not.
func TestEndingALeftAgentRemovesItsTempFolder(t *testing.T) {
	for _, noCollect := range []bool{false, true} {
		e := newEnv(t, map[string]string{"researcher": launchYAML})
		ss := &sessions{live: map[string]bool{"test": true}}
		e.m.Sessions = ss.list
		e.plane.atKill = func(p core.Profile) { ss.live[p.Name] = false }
		leftover(t, e, "test")
		dir := leftTemp(t, e, "test")
		_, err := e.m.Kill(context.Background(), KillRequest{Name: "test", Requester: access.Operator, NoCollect: noCollect})
		require.NoError(t, err)
		assert.NoDirExists(t, dir, "no-collect %v", noCollect)
	}
}

// A provisioner with no temp root gives no agent a temp folder.
func TestNoTempRootGivesNoTempFolder(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.prov.TempRoot = ""
	p := e.spawn(t, "tmp-a")
	assert.Empty(t, p.TempDir)
	_, err := e.m.Kill(context.Background(), KillRequest{Name: "tmp-a", Requester: access.Operator})
	require.NoError(t, err)
}
