package temp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// withBook gives the manager a book kept in a file of the env's own.
func withBook(t *testing.T, e *env) *Book {
	t.Helper()
	b, err := LoadBook(filepath.Join(t.TempDir(), "temps.json"))
	require.NoError(t, err)
	e.m.Book = b
	return b
}

// reload is the book as the next start of pao reads it from its file.
func reload(t *testing.T, b *Book) *Book {
	t.Helper()
	again, err := LoadBook(b.path)
	require.NoError(t, err)
	return again
}

func TestASpawnedAgentIsKeptOnRecordUntilItIsKilled(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	b := withBook(t, e)
	p, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "tmp-a", Tags: []string{"extra"}, Requester: access.Operator})
	require.NoError(t, err)

	rec, ok := reload(t, b).get("tmp-a")
	require.True(t, ok, "on record in its file")
	assert.Equal(t, p, rec.Profile, "the profile as it was built")
	assert.Equal(t, "researcher", rec.Info.Profile)
	assert.Equal(t, "local", rec.Info.Channel)
	assert.Equal(t, "operator", rec.Info.Launcher)
	assert.Equal(t, *e.now, rec.Info.Created)
	fi, err := os.Stat(b.path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), fi.Mode().Perm(), "readable by the node user alone")

	_, err = e.m.Kill(context.Background(), KillRequest{Name: "tmp-a", Requester: access.Operator})
	require.NoError(t, err)
	_, ok = reload(t, b).get("tmp-a")
	assert.False(t, ok, "its record goes with it")
}

func TestASpawnThatFailsToLaunchLeavesNoRecord(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	b := withBook(t, e)
	e.starter.fail = errors.New("no such binary")
	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "tmp-a", Requester: access.Operator})
	require.Error(t, err)
	_, ok := reload(t, b).get("tmp-a")
	assert.False(t, ok)
}

func TestASpawnWhoseRecordCannotBeKeptIsRefusedAndUndone(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	b := withBook(t, e)
	// a directory where the file goes: nothing can be written there
	require.NoError(t, os.MkdirAll(b.path, 0o700))
	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "tmp-a", Requester: access.Operator})
	require.Error(t, err, "an agent a restart would lose is not started")
	assert.NotContains(t, e.ev.all(), "start:tmp-a")
	_, ok := e.reg.TempOf("tmp-a")
	assert.False(t, ok)
	assert.Empty(t, e.channels.bound)
	assert.NoDirExists(t, e.prov.Dir("tmp-a"))
}

func TestRetagKeepsTheTagsARestartTakesBack(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	b := withBook(t, e)
	e.spawn(t, "tmp-a")
	require.NoError(t, e.m.Retag("tmp-a", []string{"alice", "later"}))
	rec, _ := reload(t, b).get("tmp-a")
	assert.Equal(t, []string{"alice", "later"}, rec.Profile.Tags)
	require.NoError(t, e.m.Retag("boss", []string{"x"}), "a name with no record is left as it is")
	_, ok := reload(t, b).get("boss")
	assert.False(t, ok)
}

func TestRestoreKeepsOwnerWhenBookWriteFails(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	b := withBook(t, e)
	require.NoError(t, b.put(Record{Profile: core.Profile{Name: "tmp-a"}, Info: registry.TempInfo{Profile: "researcher"}}))
	b.path = t.TempDir() // A directory cannot be replaced by the book file.
	p, ok, err := e.m.Restore("tmp-a")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, e.m.NodeOwner(), p.User)
}

func TestRestoreRecordsNodeOwnerForOwnerlessAgent(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	b := withBook(t, e)
	require.NoError(t, b.put(Record{Profile: core.Profile{Name: "tmp-a"}, Info: registry.TempInfo{Profile: "researcher"}}))
	p, ok, err := e.m.Restore("tmp-a")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "alice", p.User)
	rec, ok := reload(t, b).get("tmp-a")
	require.True(t, ok)
	assert.Equal(t, "alice", rec.Profile.User)

	restarted := newEnv(t, map[string]string{"researcher": launchYAML})
	restarted.m.Book = reload(t, b)
	restarted.m.NodeOwner = func() string { return "other" }
	p, ok, err = restarted.m.Restore("tmp-a")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, rec.Profile.User, p.User, "changing the node owner must not transfer a restored agent")
}

func TestRestoreWithoutNodeOwner(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	e.m.NodeOwner = func() string { return "" }
	b := withBook(t, e)
	require.NoError(t, b.put(Record{Profile: core.Profile{Name: "tmp-a"}, Info: registry.TempInfo{Profile: "researcher"}}))
	p, ok, err := e.m.Restore("tmp-a")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Empty(t, p.User)
	rec, ok := reload(t, b).get("tmp-a")
	require.True(t, ok)
	assert.Empty(t, rec.Profile.User)
}

func TestRestoreRegistersTheRecordedAgentAsItWas(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	b := withBook(t, e)
	p, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "tmp-a", Tags: []string{"extra"}, Requester: access.Operator})
	require.NoError(t, err)
	before, _ := e.reg.TempOf("tmp-a")

	// the next start of pao: a new registry, the book read from its file
	e.reg = registry.New()
	e.m.Registry, e.m.Book = e.reg, reload(t, b)
	e.channels.bound = map[string]string{}
	got, ok, err := e.m.Restore("tmp-a")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, p, got)
	v, ok := e.reg.TempOf("tmp-a")
	require.True(t, ok)
	assert.Equal(t, before.Info, v.Info, "profile, channel, launcher and created as they were")
	assert.Equal(t, p.Tags, v.Profile.Tags)
	assert.Equal(t, core.Stopped, v.State, "for the caller to mark running once it follows it")

	e.m.Rebind()
	assert.Equal(t, "local", e.channels.bound["tmp-a"], "bound to its channel again")

	_, ok, err = e.m.Restore("nobody")
	require.NoError(t, err)
	assert.False(t, ok, "a name with no record")
	_, _, err = e.m.Restore("tmp-a")
	require.Error(t, err, "an agent already registered is not taken twice")
}

func TestAWorkdirOfARecordedAgentWhoseSessionIsGoneIsHarvestedWithItsTags(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	b := withBook(t, e)
	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "tmp-a", Tags: []string{"extra"}, Requester: access.Operator})
	require.NoError(t, err)
	e.m.Registry, e.m.Book = registry.New(), reload(t, b)
	e.m.Sessions = liveSessions()

	e.m.ReclaimOrphans(context.Background())

	assert.NoDirExists(t, e.prov.Dir("tmp-a"))
	hs, err := e.store.List(access.Operator)
	require.NoError(t, err)
	require.Len(t, hs, 1)
	assert.Equal(t, "researcher", hs[0].Profile, "its record's profile")
	assert.Contains(t, hs[0].Tags, "extra", "and its tags, so it is read as its kill's would be")
	_, ok := reload(t, e.m.Book).get("tmp-a")
	assert.False(t, ok, "its record is dropped")
}

func TestTheOperatorsKillOfARecordedAgentLeftByARestartDropsItsRecord(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	b := withBook(t, e)
	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "tmp-a", Tags: []string{"extra"}, Requester: access.Operator})
	require.NoError(t, err)
	// the next start could not take it back: its session runs, pao holds no
	// agent of its name
	e.m.Registry, e.m.Book = registry.New(), reload(t, b)
	live := []string{"tmp-a"}
	e.m.Sessions = func(context.Context) ([]string, error) { return live, nil }
	e.plane.atKill = func(core.Profile) { live = nil }

	res, err := e.m.Kill(context.Background(), KillRequest{Name: "tmp-a", Requester: access.Operator})
	require.NoError(t, err)
	assert.True(t, res.Harvest.Complete)
	assert.Contains(t, res.Harvest.Tags, "extra", "harvested with its record's tags")
	_, ok := reload(t, e.m.Book).get("tmp-a")
	assert.False(t, ok, "its record is dropped with it")
}

func TestARecordWithNothingLeftIsDroppedAtStart(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	b := withBook(t, e)
	require.NoError(t, b.put(Record{Profile: core.Profile{Name: "gone"}, Info: registry.TempInfo{Profile: "researcher"}}))
	require.NoError(t, b.put(Record{Profile: core.Profile{Name: "live"}, Info: registry.TempInfo{Profile: "researcher"}}))
	e.m.Sessions = liveSessions("live")

	e.m.ReclaimOrphans(context.Background())

	again := reload(t, b)
	_, ok := again.get("gone")
	assert.False(t, ok, "no workdir, no session: nothing to take back")
	_, ok = again.get("live")
	assert.True(t, ok, "a session still runs under its name")
}

func TestARecordWithNoLaunchProfileStopsTheStart(t *testing.T) {
	b, err := LoadBook(filepath.Join(t.TempDir(), "temps.json"))
	require.NoError(t, err)
	require.NoError(t, b.put(Record{Profile: core.Profile{Name: "old"}}))
	_, err = LoadBook(b.path)
	require.ErrorContains(t, err, `agent "old" uses a retired launch format`, "every agent is started from a profile")
}

func TestARecordThatCannotBeReadStopsTheStart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "temps.json")
	require.NoError(t, os.WriteFile(path, []byte("{not json"), 0o600))
	_, err := LoadBook(path)
	require.Error(t, err)
	b, err := LoadBook(filepath.Join(t.TempDir(), "none.json"))
	require.NoError(t, err, "a missing file is no records")
	assert.Empty(t, b.names())
}

// A seeded agent's record keeps its seed, so the harvest a restart makes of
// it still names what it was made on top of (ADR-0095 point 6).
func TestASeededAgentsRecordKeepsItsSeed(t *testing.T) {
	e := seedEnv(t)
	b := withBook(t, e)
	h := harvestOf(t, e, "writer-a1b2c3", "writer", map[string]string{"notes.md": "run"})
	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "writer", Name: "w1", Seed: h.ID, Requester: access.Operator})
	require.NoError(t, err)
	rec, ok := reload(t, b).get("w1")
	require.True(t, ok)
	assert.Equal(t, h.ID, rec.Info.Seed)
}

func TestAnAgentIsReportedGoneOnceItsRecordIsDroppedAndNotBefore(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	withBook(t, e)
	var gone []string
	e.m.Gone = func(agent string) { gone = append(gone, agent) }
	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "tmp-a", Requester: access.Operator})
	require.NoError(t, err)
	assert.True(t, e.m.Recorded("tmp-a"))
	assert.Empty(t, gone, "a living agent is not gone")

	_, err = e.m.Kill(context.Background(), KillRequest{Name: "tmp-a", Requester: access.Operator})
	require.NoError(t, err)
	assert.Equal(t, []string{"tmp-a"}, gone)
	assert.False(t, e.m.Recorded("tmp-a"))
}

func TestAnAgentWhoseRecordCannotBeDroppedIsNotReportedGone(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write anything")
	}
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	b := withBook(t, e)
	var gone []string
	e.m.Gone = func(agent string) { gone = append(gone, agent) }
	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "researcher", Name: "tmp-a", Requester: access.Operator})
	require.NoError(t, err)
	dir := filepath.Dir(b.path)
	require.NoError(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	e.m.forget("tmp-a")
	assert.Empty(t, gone, "it stays on record, and the next start deals with it")
	assert.True(t, e.m.Recorded("tmp-a"))
}

func TestTaskOutputRecheckedOnAdoption(t *testing.T) {
	e := newEnv(t, map[string]string{"researcher": launchYAML})
	b := withBook(t, e)
	a := answering(e)
	a.held["chat"] = "existing"
	allowed := false
	e.m.CheckOutput = func(user, ch string) error {
		require.Equal(t, e.m.NodeOwner(), user)
		require.Equal(t, "chat", ch)
		if !allowed {
			return errors.New("channel unavailable")
		}
		return nil
	}
	req := SpawnRequest{Profile: "researcher", Name: "tmp-a", Requester: access.Operator, OneOff: true, Channel: "chat"}
	_, err := e.m.Spawn(t.Context(), req)
	require.ErrorIs(t, err, ErrBadRequest)
	require.Empty(t, e.spawned())
	allowed = true
	_, err = e.m.Spawn(t.Context(), req)
	require.NoError(t, err)
	require.Equal(t, "existing", a.held["chat"])
	require.Equal(t, "chat", e.channels.bound["tmp-a"])
	e.m.Registry, e.m.Book = registry.New(), reload(t, b)
	_, ok, err := e.m.Restore("tmp-a")
	require.NoError(t, err)
	require.True(t, ok)
	clear(e.channels.bound)
	e.m.Rebind()
	require.Equal(t, "chat", e.channels.bound["tmp-a"])
	allowed = false
	e.m.Rebind()
	require.Equal(t, "local", e.channels.bound["tmp-a"])
}

func TestRetiredLaunchRecordNeedsHarvestBeforeCutover(t *testing.T) {
	path := filepath.Join(t.TempDir(), "temps.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"old":{"profile":{"Provisioned":true},"info":{}}}`), 0o600))
	_, err := LoadBook(path)
	require.ErrorContains(t, err, "finish and harvest")
}
