package daemon

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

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
