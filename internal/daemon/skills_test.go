package daemon

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/identity"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// sourced lists subjects with their own skills sources, by name.
type sourced map[string]string

func (s sourced) Subjects() ([]identity.Subject, error) {
	out := make([]identity.Subject, 0, len(s))
	for n, src := range s {
		out = append(out, identity.Subject{Name: n, Skills: src})
	}
	return out, nil
}

// skillDir is a skills source holding the named skills.
func skillDir(t *testing.T, names ...string) string {
	t.Helper()
	dir := t.TempDir()
	index := "skills:\n"
	for _, n := range names {
		require.NoError(t, os.WriteFile(filepath.Join(dir, n+".md"), []byte("# "+n+"\n"), 0o600))
		index += "  - {name: " + n + ", file: " + n + ".md, description: about " + n + "}\n"
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "index.yaml"), []byte(index), 0o600))
	return dir
}

func skilled(name, user string, tags ...string) core.Profile {
	return core.Profile{Name: name, User: user, Tags: tags, Instructions: "CLAUDE.md", Transcript: core.Transcript{Format: "claude-code"}}
}

func TestAnAgentSavedWhileTheNodeRunsHasItsSkillsLookedUpInItsUsersSourceThenTheNodes(t *testing.T) {
	o := config.Orchestrator{
		Skills: skillDir(t, "shelve"),
		Tags:   map[string]config.Bundle{"books": {Skills: []string{"shelve", "lights"}}},
	}
	check := savedProfileCheck(registry.New(), o, sourced{"alice": skillDir(t, "lights"), "bob": ""})

	assert.NoError(t, check(skilled("a", "alice", "alice", "books")), "lights from alice's own, shelve from the node's")
	err := check(skilled("b", "bob", "bob", "books"))
	assert.ErrorContains(t, err, `skill "lights", which is in no skills source it looks in (the node's `, "bob keeps none: the node's alone")
	assert.ErrorContains(t, check(skilled("c", "", "books")), `skill "lights"`, "no user: the node's alone")
	assert.NoError(t, check(skilled("d", "bob", "bob")), "no skills, nothing to look up")

	broken := sourced{"alice": t.TempDir()}
	assert.ErrorContains(t, savedProfileCheck(registry.New(), o, broken)(skilled("a", "alice", "alice", "books")), "index.yaml",
		"a source whose index does not read: a save is refused, since what it holds cannot be checked")
}

func TestANodeStartingWarnsOfAnAgentsMissingSkillsAndDoesNotRefuseIt(t *testing.T) {
	var logged bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	o := config.Orchestrator{
		Skills: skillDir(t, "shelve"),
		Tags:   map[string]config.Bundle{"books": {Skills: []string{"shelve", "lights"}}},
	}
	warnSkillProblems(sourced{"alice": t.TempDir()}, o, []core.Profile{
		skilled("a", "alice", "alice", "books"),
		skilled("b", "", "books"),
		skilled("c", "", "none"),
	})
	out := logged.String()
	assert.Contains(t, out, "agent=a")
	assert.Contains(t, out, "index.yaml", "alice's source has no index")
	assert.Contains(t, out, "agent=b")
	assert.Contains(t, out, `skill \"lights\"`)
	assert.NotContains(t, out, "agent=c")
}

func TestARecipeWhoseSkillsAreNotInTheNodesSourceFailsTheLoad(t *testing.T) {
	dir := t.TempDir()
	recipe := "name: r\ntags: [books]\nprofile:\n  backend: claude-code\n  instructions: CLAUDE.md\n" +
		"  startup:\n    command: run\n    ready_pattern: R\n    ready_timeout: 5s\n  transcript:\n    format: claude-code\nworkdir:\n  files:\n    README.md: hi\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "r.yaml"), []byte(recipe), 0o600))
	o := config.Orchestrator{RecipesDir: dir, Skills: skillDir(t, "shelve"), Tags: map[string]config.Bundle{"books": {Skills: []string{"shelve"}}}}
	_, err := loadRecipes(o)
	require.NoError(t, err)

	o.Tags["books"] = config.Bundle{Skills: []string{"shelve", "lights"}}
	_, err = loadRecipes(o)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "r.yaml")
	assert.Contains(t, err.Error(), `skill "lights"`)

	noFile := "name: r\ntags: [books]\nprofile:\n  backend: claude-code\n" +
		"  startup:\n    command: run\n    ready_pattern: R\n    ready_timeout: 5s\n  transcript:\n    format: claude-code\nworkdir:\n  files:\n    README.md: hi\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "r.yaml"), []byte(noFile), 0o600))
	_, err = loadRecipes(o)
	assert.ErrorContains(t, err, "names no instructions file")
}

func TestASpawnWhoseTagsCarrySkillsNeedsAnInstructionsFile(t *testing.T) {
	o := config.Orchestrator{Tags: map[string]config.Bundle{"books": {Skills: []string{"shelve"}}}}
	check := tempProfileCheck(o)
	p := skilled("t", "", "books")
	p.Backend = "claude-code"
	assert.NoError(t, check(p))
	p.Instructions = ""
	assert.ErrorContains(t, check(p), "names no instructions file", "extra tags at spawn are checked too")
}

// told collects what the operator is told.
type told []string

func (t *told) tell(_ context.Context, text string) { *t = append(*t, text) }

func deliverer(o config.Orchestrator, ids subjectLister) (skillDeliverer, *told) {
	var t told
	return skillDeliverer{o: o, ids: ids, tell: t.tell}, &t
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	require.NoError(t, err)
	return string(b)
}

func TestAnAgentsSkillsAreDeliveredFromItsUsersSourceThenTheNodes(t *testing.T) {
	user := skillDir(t, "lights")
	require.NoError(t, os.WriteFile(filepath.Join(user, "lights.md"), []byte("# alice's lights\n"), 0o600))
	o := config.Orchestrator{Skills: skillDir(t, "shelve", "lights"), Tags: map[string]config.Bundle{"books": {Skills: []string{"shelve", "lights"}}}}
	d, said := deliverer(o, sourced{"alice": user})
	wd := t.TempDir()
	p := skilled("a", "alice", "alice", "books")
	p.Workdir = wd

	d.deliver(context.Background(), p)
	assert.Empty(t, *said)
	assert.Equal(t, "# alice's lights\n", readFile(t, filepath.Join(wd, ".pao", "skills", "lights.md")), "alice's own over the node's")
	assert.Equal(t, "# shelve\n", readFile(t, filepath.Join(wd, ".pao", "skills", "shelve.md")))
	assert.Contains(t, readFile(t, filepath.Join(wd, "CLAUDE.md")), "`shelve` (.pao/skills/shelve.md): about shelve")

	p.User, p.Tags = "bob", []string{"bob", "books"}
	d.deliver(context.Background(), p)
	assert.Equal(t, "# lights\n", readFile(t, filepath.Join(wd, ".pao", "skills", "lights.md")), "bob keeps none: the node's")
}

func TestASkillInNoSourceIsToldAndTheRestDelivered(t *testing.T) {
	o := config.Orchestrator{Skills: skillDir(t, "shelve"), Tags: map[string]config.Bundle{"books": {Skills: []string{"shelve", "lights"}}}}
	d, said := deliverer(o, sourced{})
	p := skilled("a", "", "books")
	p.Workdir = t.TempDir()
	d.deliver(context.Background(), p)
	require.Len(t, *said, 1)
	assert.Contains(t, (*said)[0], `agent "a": its tags carry skills in no source it looks in, so they were not delivered: lights`)
	assert.FileExists(t, filepath.Join(p.Workdir, ".pao", "skills", "shelve.md"))
	assert.NoFileExists(t, filepath.Join(p.Workdir, ".pao", "skills", "lights.md"))
}

func TestABrokenSourceLeavesAnAgentsSkillsAsTheyWere(t *testing.T) {
	user := skillDir(t, "lights")
	o := config.Orchestrator{Skills: skillDir(t, "shelve", "lights"), Tags: map[string]config.Bundle{"books": {Skills: []string{"shelve", "lights"}}}}
	d, said := deliverer(o, sourced{"alice": user})
	p := skilled("a", "alice", "alice", "books")
	p.Workdir = t.TempDir()
	d.deliver(context.Background(), p)
	before := readFile(t, filepath.Join(p.Workdir, "CLAUDE.md"))
	require.Empty(t, *said)

	require.NoError(t, os.WriteFile(filepath.Join(user, "index.yaml"), []byte("skills: [oops"), 0o600))
	d.deliver(context.Background(), p)
	require.Len(t, *said, 1)
	assert.Contains(t, (*said)[0], "left as they were")
	assert.Equal(t, before, readFile(t, filepath.Join(p.Workdir, "CLAUDE.md")), "not emptied, not switched to the node's")
	assert.Equal(t, "# lights\n", readFile(t, filepath.Join(p.Workdir, ".pao", "skills", "lights.md")))
}

func TestAnAgentWhoseTagsCarryNoSkillsHasThemTakenAway(t *testing.T) {
	o := config.Orchestrator{Skills: skillDir(t, "shelve"), Tags: map[string]config.Bundle{"books": {Skills: []string{"shelve"}}}}
	d, said := deliverer(o, sourced{})
	p := skilled("a", "", "books")
	p.Workdir = t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(p.Workdir, "CLAUDE.md"), []byte("# Mine\n"), 0o600))
	d.deliver(context.Background(), p)
	require.FileExists(t, filepath.Join(p.Workdir, ".pao", "skills", "shelve.md"))

	p.Tags = []string{"none"}
	require.NoError(t, os.WriteFile(filepath.Join(o.Skills, "index.yaml"), []byte("skills: [oops"), 0o600))
	d.deliver(context.Background(), p)
	assert.Empty(t, *said, "an agent with no skills reads no index, broken or not")
	assert.Equal(t, "# Mine\n", readFile(t, filepath.Join(p.Workdir, "CLAUDE.md")))
	assert.NoDirExists(t, filepath.Join(p.Workdir, ".pao"))
}

func TestAnInstructionsFilePaoDidNotDelimitIsToldAndLeft(t *testing.T) {
	o := config.Orchestrator{Skills: skillDir(t, "shelve"), Tags: map[string]config.Bundle{"books": {Skills: []string{"shelve"}}}}
	d, said := deliverer(o, sourced{})
	p := skilled("a", "", "books")
	p.Workdir = t.TempDir()
	broken := "# Mine\n<!-- pao:skills:begin -->\n"
	require.NoError(t, os.WriteFile(filepath.Join(p.Workdir, "CLAUDE.md"), []byte(broken), 0o600))
	d.deliver(context.Background(), p)
	require.Len(t, *said, 1)
	assert.Contains(t, (*said)[0], "CLAUDE.md was left as it was")
	assert.Equal(t, broken, readFile(t, filepath.Join(p.Workdir, "CLAUDE.md")))
	assert.FileExists(t, filepath.Join(p.Workdir, ".pao", "skills", "shelve.md"))

	require.NoError(t, os.RemoveAll(filepath.Join(p.Workdir, ".pao")))
	require.NoError(t, os.Symlink(t.TempDir(), filepath.Join(p.Workdir, ".pao")))
	*said = nil
	d.deliver(context.Background(), p)
	require.Len(t, *said, 1)
	assert.Contains(t, (*said)[0], "could not be delivered")
}

func TestAnAgentWithNowhereToListSkillsIsLeftAlone(t *testing.T) {
	o := config.Orchestrator{Skills: skillDir(t, "shelve"), Tags: map[string]config.Bundle{"books": {Skills: []string{"shelve"}}}}
	d, said := deliverer(o, sourced{})
	p := skilled("a", "", "books")
	p.Workdir = t.TempDir()
	p.Instructions = ""
	d.deliver(context.Background(), p)
	assert.Empty(t, *said)
	assert.NoDirExists(t, filepath.Join(p.Workdir, ".pao"))
}

// TestAnAgentsSkillsAreThereBeforeItsBackendStarts starts an agent whose
// backend, as its first act, copies its instructions file: what it copied is
// what a real backend would read at the start of its session (ADR-0070
// point 6).
func TestAnAgentsSkillsAreThereBeforeItsBackendStarts(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not installed")
	}
	var wd string
	n := startNodeWith(t, map[string]string{"bee": ""}, func(dir, _ string, cfg *config.Config) {
		wd = filepath.Join(dir, "bee-wd")
		require.NoError(t, os.MkdirAll(wd, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(wd, "CLAUDE.md"), []byte("# Bee\n"), 0o600))
		script := filepath.Join(dir, "reads-first.sh")
		require.NoError(t, os.WriteFile(script, []byte("#!/bin/bash\ncp \"$WD/CLAUDE.md\" \"$WD/seen-at-start\"\necho \"READY>\"\nwhile IFS= read -r line; do :; done\n"), 0o700))
		cfg.Orchestrator.Skills = skillDir(t, "shelve")
		cfg.Orchestrator.Tags = map[string]config.Bundle{"team": {Skills: []string{"shelve"}}}
		cfg.Profiles[0].Workdir = wd
		cfg.Profiles[0].Instructions = "CLAUDE.md"
		cfg.Profiles[0].Startup.Command = fmt.Sprintf("env WD=%s bash %s", wd, script)
		cfg.Profiles[0].Startup.ReadyTimeout = 10 * time.Second
	})
	require.NoError(t, n.client.AgentAction(context.Background(), "bee", "start"))
	require.Eventually(t, func() bool {
		_, err := os.Stat(filepath.Join(wd, "seen-at-start"))
		return err == nil
	}, 15*time.Second, 20*time.Millisecond)
	seen := readFile(t, filepath.Join(wd, "seen-at-start"))
	assert.True(t, strings.HasPrefix(seen, "# Bee\n\n<!-- pao:skills:begin -->"), "its own text, then the block")
	assert.Contains(t, seen, "`shelve` (.pao/skills/shelve.md): about shelve")
	assert.Equal(t, "# shelve\n", readFile(t, filepath.Join(wd, ".pao", "skills", "shelve.md")))
}
