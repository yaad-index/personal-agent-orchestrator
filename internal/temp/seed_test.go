package temp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/harvest"
)

// writerYAML is a profile whose agents read CLAUDE.md as their instructions.
var writerYAML = strings.Replace(strings.Replace(launchYAML, "name: researcher", "name: writer", 1),
	"backend: claude-code\n", "backend: claude-code\ninstructions: CLAUDE.md\n", 1)

func seedEnv(t *testing.T, opts ...func(*env)) *env {
	t.Helper()
	return newEnv(t, map[string]string{"writer": writerYAML, "researcher": launchYAML}, opts...)
}

func seedFile(t *testing.T, root, rel, content string, mode os.FileMode) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
	require.NoError(t, os.WriteFile(p, []byte(content), mode))
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	require.NoError(t, err)
	return string(b)
}

// harvestOf harvests a workdir holding files as agent's, from profile.
func harvestOf(t *testing.T, e *env, agent, profile string, files map[string]string) harvest.Manifest {
	t.Helper()
	wd := t.TempDir()
	for rel, content := range files {
		seedFile(t, wd, rel, content, 0o600)
	}
	*e.now = e.now.Add(60e9)
	m, err := e.store.Harvest(context.Background(), agent, profile, harvest.Origin{User: "owner"}, nil, wd, access.Operator)
	require.NoError(t, err)
	return m
}

// A launch seeded from a harvest of its profile's lineage has the harvest as
// its workdir, as the run it was taken from left it, in place of the profile's
// source, and its instructions file says what it continues (ADR-0089).
func TestASeededLaunchContinuesTheHarvestItIsSeededFrom(t *testing.T) {
	e := seedEnv(t)
	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "writer", Name: "w1", Tags: []string{"previous"}, Requester: access.Operator})
	require.NoError(t, err)
	w1 := e.prov.Dir("w1")
	assert.Equal(t, "hello", readFile(t, filepath.Join(w1, "README.md")), "a fresh launch has its profile's source")
	assert.NoFileExists(t, filepath.Join(w1, "CLAUDE.md"), "and is told nothing")

	seedFile(t, w1, "README.md", "edited by the run", 0o600)
	seedFile(t, w1, "notes/day1.md", "what I found", 0o600)
	seedFile(t, w1, "run.sh", "#!/bin/sh", 0o700)
	seedFile(t, w1, ".git/HEAD", "ref: refs/heads/work", 0o600)
	seedFile(t, w1, "CLAUDE.md", "# My own notes\n", 0o600)
	killed, err := e.m.Kill(context.Background(), KillRequest{Name: "w1", Requester: access.Operator})
	require.NoError(t, err)
	assert.Equal(t, "writer", killed.Harvest.Profile)

	p, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "writer", Name: "w2", Tags: []string{"current"}, Seed: SeedLatest, Requester: access.Operator})
	require.NoError(t, err)
	assert.Equal(t, []string{"current", "writer"}, p.Tags)
	assert.Equal(t, "writer", p.TemplateName)
	assert.Equal(t, "edited by the run", readFile(t, filepath.Join(p.Workdir, "README.md")), "the harvest, not the profile's source")
	assert.Equal(t, "what I found", readFile(t, filepath.Join(p.Workdir, "notes/day1.md")))
	assert.Equal(t, "ref: refs/heads/work", readFile(t, filepath.Join(p.Workdir, ".git/HEAD")), ".git included")
	info, err := os.Stat(filepath.Join(p.Workdir, "run.sh"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), info.Mode().Perm(), "the mode it was harvested with")
	instr := readFile(t, filepath.Join(p.Workdir, "CLAUDE.md"))
	assert.True(t, strings.HasPrefix(instr, "# My own notes\n\n<!-- pao:seed:begin -->\n"), "the run's own instructions kept, the note after them:\n%s", instr)
	assert.Contains(t, instr, "Your working directory continues harvest "+killed.Harvest.ID+" of agent w1, from ")

	// Seeded again from that run's harvest: one note, naming the newer harvest.
	again, err := e.m.Kill(context.Background(), KillRequest{Name: "w2", Requester: access.Operator})
	require.NoError(t, err)
	p, err = e.m.Spawn(context.Background(), SpawnRequest{Profile: "writer", Name: "w3", Seed: again.Harvest.ID, Requester: access.Operator})
	require.NoError(t, err)
	instr = readFile(t, filepath.Join(p.Workdir, "CLAUDE.md"))
	assert.Equal(t, 1, strings.Count(instr, "<!-- pao:seed:begin -->"), instr)
	assert.Contains(t, instr, "continues harvest "+again.Harvest.ID+" of agent w2")
	assert.NotContains(t, instr, killed.Harvest.ID)
	assert.Empty(t, killed.Harvest.Seed, "a fresh launch's harvest is a root")
	assert.True(t, killed.Harvest.Fresh, "and says it was made fresh")
	assert.False(t, again.Harvest.Fresh)
	assert.Equal(t, killed.Harvest.ID, again.Harvest.Seed, "a seeded one's names what it was made on top of")
	assert.Contains(t, instr, "as it left it")
}

// A seed from a harvest the operator changed tells the agent what changed, so
// it is never told it has what the run left when it has not (ADR-0095 point 4).
func TestASeedFromAChangedHarvestSaysWhatTheOperatorChanged(t *testing.T) {
	e := seedEnv(t, func(e *env) {
		e.store = harvest.New(filepath.Join(filepath.Dir(e.prov.Root), "harvest"), nil, harvest.WithClock(func() time.Time { return *e.now }))
	})
	// Simulate a manifest saved by a version that allowed curation.
	h := harvestOf(t, e, "writer-a1b2c3", "writer", map[string]string{"notes.md": "run", "brief.md": "from the operator"})
	h.Changes = []harvest.Change{
		{Op: harvest.ChangeAdd, Path: "brief.md", Time: *e.now},
		{Op: harvest.ChangeDelete, Path: "old.md", Time: *e.now},
		{Op: harvest.ChangeLabel, Label: "curated", Time: e.now.Add(time.Hour)},
	}
	data, err := json.Marshal(h)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(e.prov.Root), "harvest", h.ID, "manifest.json"), data, 0600))

	p, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "writer", Name: "w1", Seed: h.ID, Requester: access.Operator})
	require.NoError(t, err)
	assert.Equal(t, "from the operator", readFile(t, filepath.Join(p.Workdir, "brief.md")), "the harvest as it stands")
	assert.NoFileExists(t, filepath.Join(p.Workdir, "old.md"))
	instr := readFile(t, filepath.Join(p.Workdir, "CLAUDE.md"))
	assert.Contains(t, instr, "with the operator's changes since, the last at "+h.Changes[1].Time.Format(time.RFC3339)+": added brief.md; deleted old.md.")
	assert.NotContains(t, instr, "as it left it")
}

// SeedLatest is the newest complete harvest of the profile's lineage, an older
// one with a generated name included; never another profile's, or one in part.
func TestTheLatestSeedIsTheNewestCompleteHarvestOfTheLineage(t *testing.T) {
	e := seedEnv(t, func(e *env) {
		e.store = harvest.New(filepath.Join(t.TempDir(), "h"), nil, harvest.WithLimits(2, 1<<20))
	})
	old := harvestOf(t, e, "writer-0a1b2c", "", map[string]string{"f": "from before harvests recorded a profile"})
	p, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "writer", Name: "a", Seed: SeedLatest, Requester: access.Operator})
	require.NoError(t, err)
	assert.Equal(t, "from before harvests recorded a profile", readFile(t, filepath.Join(p.Workdir, "f")))
	assert.Contains(t, readFile(t, filepath.Join(p.Workdir, "CLAUDE.md")), old.ID)

	good := harvestOf(t, e, "w", "writer", map[string]string{"f": "good"})
	harvestOf(t, e, "w", "writer", map[string]string{"f": "x", "g": "y", "h": "z"}) // in part: over the limit
	harvestOf(t, e, "r", "researcher", map[string]string{"f": "another profile's"})
	p, err = e.m.Spawn(context.Background(), SpawnRequest{Profile: "writer", Name: "b", Seed: SeedLatest, Requester: access.Operator})
	require.NoError(t, err)
	assert.Equal(t, "good", readFile(t, filepath.Join(p.Workdir, "f")))
	assert.Contains(t, readFile(t, filepath.Join(p.Workdir, "CLAUDE.md")), good.ID)
}

// A seed that can't be had refuses the launch, and nothing is made.
func TestASeedThatCannotBeHadRefusesTheLaunch(t *testing.T) {
	e := seedEnv(t, func(e *env) {
		e.store = harvest.New(filepath.Join(t.TempDir(), "h"), nil, harvest.WithLimits(2, 1<<20))
	})
	try := func(profile, seed string) error {
		t.Helper()
		_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: profile, Name: "a", Seed: seed, Requester: access.Operator})
		assert.Empty(t, dirs(t, e.prov.Root), "%s: no workdir", seed)
		assert.Empty(t, e.spawned(), "%s: nothing registered", seed)
		return err
	}
	assert.ErrorIs(t, try("writer", SeedLatest), ErrBadRequest, "no harvest of the lineage yet")
	assert.ErrorIs(t, try("writer", "writer-20261209t120000z-abcdef"), harvest.ErrNotFound)
	part := harvestOf(t, e, "w", "writer", map[string]string{"f": "x", "g": "y", "h": "z"})
	assert.ErrorIs(t, try("writer", part.ID), ErrBadRequest, "a harvest in part")
	assert.ErrorIs(t, try("writer", SeedLatest), ErrBadRequest, "the only harvest of the lineage is in part")
	mine := harvestOf(t, e, "researcher-0a1b2c", "researcher", map[string]string{"f": "x"})
	err := try("researcher", mine.ID)
	assert.ErrorIs(t, err, ErrBadRequest)
	assert.ErrorContains(t, err, "no instructions file", "an agent that could not be told what it continues is not seeded")
}

// The operator may seed a launch from any harvest it may read, of another
// profile or of none, and the agent is told where it came from; an agent's seed
// stays within its profile's lineage (ADR-0096).
func TestTheOperatorSeedsFromAnyHarvestAnAgentOnlyFromItsLineage(t *testing.T) {
	e := seedEnv(t, func(e *env) { e.gate.allow = true })
	other := harvestOf(t, e, "r", "researcher", map[string]string{"f": "another profile's"})
	none := harvestOf(t, e, "scribe", "", map[string]string{"f": "of no profile"})

	p, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "writer", Name: "a", Seed: other.ID, Requester: access.Operator})
	require.NoError(t, err)
	assert.Equal(t, "another profile's", readFile(t, filepath.Join(p.Workdir, "f")))
	assert.Contains(t, readFile(t, filepath.Join(p.Workdir, "CLAUDE.md")), "continues harvest "+other.ID+" of agent r, from ")
	assert.Contains(t, readFile(t, filepath.Join(p.Workdir, "CLAUDE.md")), ", a run of profile researcher, not of writer: ")
	p, err = e.m.Spawn(context.Background(), SpawnRequest{Profile: "writer", Name: "b", Seed: none.ID, Requester: access.Operator})
	require.NoError(t, err)
	assert.Equal(t, "of no profile", readFile(t, filepath.Join(p.Workdir, "f")))
	assert.Contains(t, readFile(t, filepath.Join(p.Workdir, "CLAUDE.md")), ", a run that records no profile: ")

	e.store = harvest.New(filepath.Join(t.TempDir(), "h"), allowAgents{})
	e.m.Harvests, e.m.Auth, e.m.Carries = e.store, allowAgents{}, carrying("boss", "research")
	other = harvestOf(t, e, "r", "researcher", map[string]string{"f": "x"})
	none = harvestOf(t, e, "scribe", "", map[string]string{"f": "x"})
	for _, id := range []string{other.ID, none.ID} {
		_, err = e.m.Spawn(context.Background(), SpawnRequest{Profile: "writer", Name: "c", Seed: id, Requester: access.Agent("boss")})
		assert.ErrorIs(t, err, ErrBadRequest, "an agent's seed is of its profile's lineage: %s", id)
	}
	own := harvestOf(t, e, "w", "writer", map[string]string{"f": "x"})
	_, err = e.m.Spawn(context.Background(), SpawnRequest{Profile: "writer", Name: "c", Seed: own.ID, Requester: access.Agent("boss")})
	require.NoError(t, err)
	assert.NotContains(t, readFile(t, filepath.Join(e.prov.Dir("c"), "CLAUDE.md")), "a run of profile", "its own profile's needs no word")
}

// An agent seeds its launch only from a harvest it may read, and the gate
// sees which.
func TestAnAgentSeedsOnlyFromAHarvestItMayReadAndTheGateSeesIt(t *testing.T) {
	e := seedEnv(t, func(e *env) { e.gate.allow = true })
	e.m.Auth = allowAgents{}
	e.m.Carries = carrying("boss", "research")
	h := harvestOf(t, e, "w", "writer", map[string]string{"f": "x"})

	_, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "writer", Name: "a", Seed: h.ID, Requester: access.Agent("boss")})
	assert.ErrorIs(t, err, harvest.ErrNotFound, "the store is the operator's alone to read")
	_, err = e.m.Spawn(context.Background(), SpawnRequest{Profile: "writer", Name: "a", Seed: SeedLatest, Requester: access.Agent("boss")})
	assert.ErrorIs(t, err, ErrBadRequest, "none it may read")
	assert.Empty(t, e.gate.got, "refused before the gate is asked")

	e.store = harvest.New(filepath.Join(t.TempDir(), "h"), allowAgents{})
	e.m.Harvests = e.store
	h = harvestOf(t, e, "w", "writer", map[string]string{"f": "readable"})
	p, err := e.m.Spawn(context.Background(), SpawnRequest{Profile: "writer", Name: "a", Seed: SeedLatest, Requester: access.Agent("boss")})
	require.NoError(t, err)
	assert.Equal(t, "readable", readFile(t, filepath.Join(p.Workdir, "f")))
	require.Len(t, e.gate.got, 1)
	assert.JSONEq(t, `{"profile":"writer","agent":"a","seed":"`+h.ID+`"}`, string(e.gate.got[0].Input))
}

func TestOneOffCannotBeSeeded(t *testing.T) {
	e := seedEnv(t)
	h := harvestOf(t, e, "w", "writer", map[string]string{"notes": "private"})
	_, err := e.m.Spawn(t.Context(), SpawnRequest{Profile: "writer", Tags: []string{"reports"}, Name: "job", OneOff: true, Seed: h.ID, Requester: access.Operator})
	require.ErrorIs(t, err, ErrBadRequest)
	assert.ErrorContains(t, err, "must start fresh")
	assert.NoDirExists(t, e.prov.Dir("job"))
}

func TestAReadableLegacyHarvestCanSeedByIDWithoutGrantingLineage(t *testing.T) {
	root := t.TempDir()
	e := seedEnv(t, func(e *env) {
		e.store = harvest.New(root, allowAgents{})
		e.gate.allow = true
	})
	e.m.Auth = allowAgents{}
	e.m.Carries = carrying("boss", "research")
	old := harvestOf(t, e, "writer-123abc", "", map[string]string{"notes": "historical"})
	old.LegacyOrigin = "legacy"
	data, err := json.Marshal(old)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(root, old.ID, "manifest.json"), data, 0o600))

	req := SpawnRequest{Profile: "writer", Name: "next", Tags: []string{"research"}, Seed: SeedLatest, Requester: access.Operator}
	_, err = e.m.Spawn(t.Context(), req)
	require.ErrorIs(t, err, ErrBadRequest)
	req.Seed, req.Requester = old.ID, access.Agent("boss")
	_, err = e.m.Spawn(t.Context(), req)
	require.ErrorContains(t, err, "lineage")
	req.Requester = access.Operator
	p, err := e.m.Spawn(t.Context(), req)
	require.NoError(t, err)
	assert.Equal(t, "historical", readFile(t, filepath.Join(p.Workdir, "notes")))
	assert.Equal(t, []string{"research", "writer"}, p.Tags)
	assert.Equal(t, "writer", p.TemplateName)
}
