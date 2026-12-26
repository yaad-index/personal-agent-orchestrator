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
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// restart is the next start of pao: a new registry, the book read from its
// file, and the sessions that outlived it.
func restart(t *testing.T, e *env, b *Book, live ...string) {
	t.Helper()
	e.reg = registry.New()
	e.m.Registry, e.m.Book = e.reg, reload(t, b)
	e.m.Sessions = liveSessions(live...)
}

func TestAStoppedAgentTheOperatorLaunchedIsTakenBackStoppedWithItsHome(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": recipeYAML})
	b := withBook(t, e)
	p := e.spawn(t, "tmp-a")
	require.NoError(t, os.WriteFile(filepath.Join(p.Workdir, "notes.md"), []byte("kept"), 0o600))
	restart(t, e, b)

	got := e.m.RestoreStopped(context.Background())
	e.m.ReclaimOrphans(context.Background())

	assert.Equal(t, []string{"tmp-a"}, got)
	v, ok := e.reg.TempOf("tmp-a")
	require.True(t, ok, "registered again")
	assert.Equal(t, core.Stopped, v.State)
	assert.Equal(t, p, v.Profile)
	assert.FileExists(t, filepath.Join(p.Workdir, "notes.md"), "a restart neither collects nor removes its home")
	hs, err := e.store.List(access.Operator)
	require.NoError(t, err)
	assert.Empty(t, hs, "nothing was harvested")
	_, kept := reload(t, e.m.Book).get("tmp-a")
	assert.True(t, kept, "its record stays")
}

func TestATasksOneOffWhoseSessionIsGoneIsStillReclaimed(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": recipeYAML})
	b := withBook(t, e)
	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "tmp-a", Requester: access.Operator, OneOff: true})
	require.NoError(t, err)
	restart(t, e, b)

	got := e.m.RestoreStopped(context.Background())
	e.m.ReclaimOrphans(context.Background())

	assert.Empty(t, got)
	_, ok := e.reg.TempOf("tmp-a")
	assert.False(t, ok)
	assert.NoDirExists(t, e.prov.Dir("tmp-a"), "harvested and removed, as ADR-0084 has it")
}

func TestRestoreStoppedLeavesALiveOneToAdoptionAndOneWithNoHomeAlone(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": recipeYAML})
	b := withBook(t, e)
	e.spawn(t, "tmp-live")
	gone := e.spawn(t, "tmp-gone")
	require.NoError(t, os.RemoveAll(gone.Workdir))
	restart(t, e, b, "tmp-live")

	assert.Empty(t, e.m.RestoreStopped(context.Background()))
	_, ok := e.reg.TempOf("tmp-live")
	assert.False(t, ok, "a live session is the adopter's to take back")
	_, ok = e.reg.TempOf("tmp-gone")
	assert.False(t, ok, "nothing is left of it to start again")
}

func TestRestoreStoppedSkipsAnAgentAlreadyTakenBack(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": recipeYAML})
	b := withBook(t, e)
	e.spawn(t, "tmp-a")
	restart(t, e, b)
	_, ok, err := e.m.Restore("tmp-a")
	require.NoError(t, err)
	require.True(t, ok)

	assert.Empty(t, e.m.RestoreStopped(context.Background()))
}

func TestCollectHarvestsAStoppedAgentAndLeavesItAsItIs(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": recipeYAML})
	b := withBook(t, e)
	p := e.spawn(t, "tmp-a")
	require.NoError(t, os.WriteFile(filepath.Join(p.Workdir, "result.txt"), []byte("the answer"), 0o600))
	e.m.Sessions = liveSessions()

	m, err := e.m.Collect(context.Background(), "tmp-a", access.Operator)
	require.NoError(t, err)

	got, err := e.store.Read(access.Operator, m.ID, "result.txt")
	require.NoError(t, err)
	assert.Equal(t, "the answer", string(got))
	assert.Equal(t, "researcher", m.Profile)
	assert.FileExists(t, filepath.Join(p.Workdir, "result.txt"), "its home is not removed")
	_, ok := e.reg.TempOf("tmp-a")
	assert.True(t, ok, "it is not ended")
	_, kept := reload(t, b).get("tmp-a")
	assert.True(t, kept, "its record stays")
	assert.Equal(t, "local", e.channels.bound["tmp-a"], "nor unbound")
}

func TestCollectIsTheOperatorsAlone(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": recipeYAML})
	e.spawn(t, "tmp-a")
	e.m.Sessions = liveSessions()

	_, err := e.m.Collect(context.Background(), "tmp-a", access.Agent("boss"))
	require.ErrorIs(t, err, ErrDenied)
	hs, _ := e.store.List(access.Operator)
	assert.Empty(t, hs)
}

func TestCollectRefusesARunningAgentAOneOffAndAnUnknownName(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": recipeYAML})
	e.spawn(t, "tmp-run")
	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "tmp-task", Requester: access.Operator, OneOff: true})
	require.NoError(t, err)
	e.m.Sessions = liveSessions("tmp-run")

	_, err = e.m.Collect(context.Background(), "tmp-run", access.Operator)
	require.ErrorIs(t, err, ErrBadRequest, "stop it first")
	_, err = e.m.Collect(context.Background(), "tmp-task", access.Operator)
	require.ErrorIs(t, err, ErrBadRequest, "a task's one-off is collected when it ends")
	_, err = e.m.Collect(context.Background(), "nobody", access.Operator)
	require.ErrorIs(t, err, ErrNotFound)
	_, err = e.m.Collect(context.Background(), "boss", access.Operator)
	require.ErrorIs(t, err, ErrNotFound, "a configured agent has no pao-managed home to collect")
	hs, _ := e.store.List(access.Operator)
	assert.Empty(t, hs)
}
