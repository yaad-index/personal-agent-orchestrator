package temp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/harvest"
)

// writerYAML is a recipe whose agents read CLAUDE.md as their instructions.
var writerYAML = strings.Replace(strings.Replace(recipeYAML, "name: researcher", "name: writer", 1),
	"  backend: claude-code\n", "  backend: claude-code\n  instructions: CLAUDE.md\n", 1)

func seedEnv(t *testing.T, opts ...func(*env)) *env {
	t.Helper()
	return newEnv(t, map[string]string{"writer": writerYAML, "researcher": recipeYAML}, opts...)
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

// harvestOf harvests a workdir holding files as agent's, from recipe.
func harvestOf(t *testing.T, e *env, agent, recipe string, files map[string]string) harvest.Manifest {
	t.Helper()
	wd := t.TempDir()
	for rel, content := range files {
		seedFile(t, wd, rel, content, 0o600)
	}
	*e.now = e.now.Add(60e9)
	m, err := e.store.Harvest(context.Background(), agent, recipe, nil, wd, access.Operator)
	require.NoError(t, err)
	return m
}

// A launch seeded from a harvest of its recipe's lineage has the harvest as
// its workdir, as the run it was taken from left it, in place of the recipe's
// source, and its instructions file says what it continues (ADR-0089).
func TestASeededLaunchContinuesTheHarvestItIsSeededFrom(t *testing.T) {
	e := seedEnv(t)
	_, err := e.m.Spawn(context.Background(), SpawnRequest{Recipe: "writer", Name: "w1", Requester: access.Operator})
	require.NoError(t, err)
	w1 := e.prov.Dir("w1")
	assert.Equal(t, "hello", readFile(t, filepath.Join(w1, "README.md")), "a fresh launch has its recipe's source")
	assert.NoFileExists(t, filepath.Join(w1, "CLAUDE.md"), "and is told nothing")

	seedFile(t, w1, "README.md", "edited by the run", 0o600)
	seedFile(t, w1, "notes/day1.md", "what I found", 0o600)
	seedFile(t, w1, "run.sh", "#!/bin/sh", 0o700)
	seedFile(t, w1, ".git/HEAD", "ref: refs/heads/work", 0o600)
	seedFile(t, w1, "CLAUDE.md", "# My own notes\n", 0o600)
	killed, err := e.m.Kill(context.Background(), KillRequest{Name: "w1", Requester: access.Operator})
	require.NoError(t, err)
	assert.Equal(t, "writer", killed.Harvest.Recipe)

	p, err := e.m.Spawn(context.Background(), SpawnRequest{Recipe: "writer", Name: "w2", Seed: SeedLatest, Requester: access.Operator})
	require.NoError(t, err)
	assert.Equal(t, "edited by the run", readFile(t, filepath.Join(p.Workdir, "README.md")), "the harvest, not the recipe's source")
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
	p, err = e.m.Spawn(context.Background(), SpawnRequest{Recipe: "writer", Name: "w3", Seed: again.Harvest.ID, Requester: access.Operator})
	require.NoError(t, err)
	instr = readFile(t, filepath.Join(p.Workdir, "CLAUDE.md"))
	assert.Equal(t, 1, strings.Count(instr, "<!-- pao:seed:begin -->"), instr)
	assert.Contains(t, instr, "continues harvest "+again.Harvest.ID+" of agent w2")
	assert.NotContains(t, instr, killed.Harvest.ID)
}

// SeedLatest is the newest complete harvest of the recipe's lineage, an older
// one with a generated name included; never another recipe's, or one in part.
func TestTheLatestSeedIsTheNewestCompleteHarvestOfTheLineage(t *testing.T) {
	e := seedEnv(t, func(e *env) {
		e.store = harvest.New(filepath.Join(t.TempDir(), "h"), nil, harvest.WithLimits(2, 1<<20))
	})
	old := harvestOf(t, e, "writer-0a1b2c", "", map[string]string{"f": "from before harvests recorded a recipe"})
	p, err := e.m.Spawn(context.Background(), SpawnRequest{Recipe: "writer", Name: "a", Seed: SeedLatest, Requester: access.Operator})
	require.NoError(t, err)
	assert.Equal(t, "from before harvests recorded a recipe", readFile(t, filepath.Join(p.Workdir, "f")))
	assert.Contains(t, readFile(t, filepath.Join(p.Workdir, "CLAUDE.md")), old.ID)

	good := harvestOf(t, e, "w", "writer", map[string]string{"f": "good"})
	harvestOf(t, e, "w", "writer", map[string]string{"f": "x", "g": "y", "h": "z"}) // in part: over the limit
	harvestOf(t, e, "r", "researcher", map[string]string{"f": "another recipe's"})
	p, err = e.m.Spawn(context.Background(), SpawnRequest{Recipe: "writer", Name: "b", Seed: SeedLatest, Requester: access.Operator})
	require.NoError(t, err)
	assert.Equal(t, "good", readFile(t, filepath.Join(p.Workdir, "f")))
	assert.Contains(t, readFile(t, filepath.Join(p.Workdir, "CLAUDE.md")), good.ID)
}

// A seed that can't be had refuses the launch, and nothing is made.
func TestASeedThatCannotBeHadRefusesTheLaunch(t *testing.T) {
	e := seedEnv(t, func(e *env) {
		e.store = harvest.New(filepath.Join(t.TempDir(), "h"), nil, harvest.WithLimits(2, 1<<20))
	})
	try := func(recipe, seed string) error {
		t.Helper()
		_, err := e.m.Spawn(context.Background(), SpawnRequest{Recipe: recipe, Name: "a", Seed: seed, Requester: access.Operator})
		assert.Empty(t, dirs(t, e.prov.Root), "%s: no workdir", seed)
		assert.Empty(t, e.reg.Temps(), "%s: nothing registered", seed)
		return err
	}
	assert.ErrorIs(t, try("writer", SeedLatest), ErrBadRequest, "no harvest of the lineage yet")
	assert.ErrorIs(t, try("writer", "writer-20261209t120000z-abcdef"), harvest.ErrNotFound)
	other := harvestOf(t, e, "r", "researcher", map[string]string{"f": "x"})
	assert.ErrorIs(t, try("writer", other.ID), ErrBadRequest, "another recipe's harvest")
	named := harvestOf(t, e, "scribe", "", map[string]string{"f": "x"})
	assert.ErrorIs(t, try("writer", named.ID), ErrBadRequest, "a harvest of no recipe, not named from this one")
	part := harvestOf(t, e, "w", "writer", map[string]string{"f": "x", "g": "y", "h": "z"})
	assert.ErrorIs(t, try("writer", part.ID), ErrBadRequest, "a harvest in part")
	assert.ErrorIs(t, try("writer", SeedLatest), ErrBadRequest, "the only harvest of the lineage is in part")
	mine := harvestOf(t, e, "researcher-0a1b2c", "researcher", map[string]string{"f": "x"})
	err := try("researcher", mine.ID)
	assert.ErrorIs(t, err, ErrBadRequest)
	assert.ErrorContains(t, err, "no instructions file", "an agent that could not be told what it continues is not seeded")
}

// An agent seeds its launch only from a harvest it may read, and the gate
// sees which.
func TestAnAgentSeedsOnlyFromAHarvestItMayReadAndTheGateSeesIt(t *testing.T) {
	e := seedEnv(t, func(e *env) { e.gate.allow = true })
	e.m.Auth = allowAgents{}
	e.m.Carries = carrying("boss", "research")
	h := harvestOf(t, e, "w", "writer", map[string]string{"f": "x"})

	_, err := e.m.Spawn(context.Background(), SpawnRequest{Recipe: "writer", Name: "a", Seed: h.ID, Requester: access.Agent("boss")})
	assert.ErrorIs(t, err, harvest.ErrNotFound, "the store is the operator's alone to read")
	_, err = e.m.Spawn(context.Background(), SpawnRequest{Recipe: "writer", Name: "a", Seed: SeedLatest, Requester: access.Agent("boss")})
	assert.ErrorIs(t, err, ErrBadRequest, "none it may read")
	assert.Empty(t, e.gate.got, "refused before the gate is asked")

	e.store = harvest.New(filepath.Join(t.TempDir(), "h"), allowAgents{})
	e.m.Harvests = e.store
	h = harvestOf(t, e, "w", "writer", map[string]string{"f": "readable"})
	p, err := e.m.Spawn(context.Background(), SpawnRequest{Recipe: "writer", Name: "a", Seed: SeedLatest, Requester: access.Agent("boss")})
	require.NoError(t, err)
	assert.Equal(t, "readable", readFile(t, filepath.Join(p.Workdir, "f")))
	require.Len(t, e.gate.got, 1)
	assert.JSONEq(t, `{"recipe":"writer","agent":"a","seed":"`+h.ID+`"}`, string(e.gate.got[0].Input))
}
