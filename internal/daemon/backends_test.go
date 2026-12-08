package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/recipe"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/temp"
	"github.com/yaad-index/personal-agent-orchestrator/internal/workfile"
)

type fileList struct {
	templates []local.TemplateJSON
	agents    map[string]string
	err       error
}

func (f fileList) Templates() ([]local.TemplateJSON, error)   { return f.templates, f.err }
func (f fileList) AgentTemplates() (map[string]string, error) { return f.agents, nil }

func recipesOnBackends(t *testing.T, backends map[string]string) *temp.Manager {
	t.Helper()
	dir := t.TempDir()
	for name, backend := range backends {
		text := "name: " + name + "\nprofile:\n  backend: " + backend + "\n  startup:\n    command: run\n    ready_pattern: R\n    ready_timeout: 5s\n" +
			"  transcript:\n    format: claude-code\nworkdir:\n  files:\n    README.md: hi\n"
		require.NoError(t, os.WriteFile(filepath.Join(dir, name+".yaml"), []byte(text), 0o600))
	}
	return &temp.Manager{Recipes: func() (*recipe.Set, error) { return recipe.LoadDir(dir) }}
}

func TestTheNodePageGroupsTemplatesAgentsAndRecipesByBackend(t *testing.T) {
	reg := registry.New()
	require.NoError(t, reg.Add(core.Profile{Name: "notes", Backend: "claude-code", Account: "team"}))
	require.NoError(t, reg.Add(core.Profile{Name: "coder", Backend: "other-cli"}))
	require.NoError(t, reg.Add(core.Profile{Name: "far", Backend: "claude-code", Node: "n2"}))
	require.NoError(t, reg.AddTemp(core.Profile{Name: "tmp-1", Backend: "claude-code"}, registry.TempInfo{Recipe: "researcher"}))
	require.NoError(t, reg.SetState("notes", core.Running))
	files := fileList{
		templates: []local.TemplateJSON{{Name: "sonnet", Backend: "claude-code", Account: "team"}, {Name: "oc", Backend: "other-cli"}, {Name: "broken", Error: "bad"}},
		// "far" is another node's agent: a file of that name here is not its template
		agents: map[string]string{"notes": "sonnet", "coder": "oc", "far": "sonnet"},
	}

	got, err := backendsOf(reg, files, recipesOnBackends(t, map[string]string{"researcher": "claude-code"}))()
	require.NoError(t, err)
	require.Len(t, got, 2, "a template that would not load is left out, not listed under an empty backend")
	assert.Equal(t, local.BackendJSON{Name: "claude-code",
		Templates: []local.BackendTemplateJSON{{Name: "sonnet", Account: "team"}},
		Agents: []local.BackendAgentJSON{
			{Name: "far", Node: "n2", State: "stopped"},
			{Name: "notes", Template: "sonnet", Account: "team", State: "running"},
			{Name: "tmp-1", Temporary: true, Recipe: "researcher", State: "stopped"},
		},
		Recipes: []string{"researcher"}}, got[0], "in order of name; another node's agent has no template here")
	assert.Equal(t, local.BackendJSON{Name: "other-cli",
		Templates: []local.BackendTemplateJSON{{Name: "oc"}},
		Agents:    []local.BackendAgentJSON{{Name: "coder", Template: "oc", State: "stopped"}},
		Recipes:   []string{}}, got[1])
}

func TestTheNodePageShowsBackendsWithoutTemplatesOrRecipes(t *testing.T) {
	reg := registry.New()
	require.NoError(t, reg.Add(core.Profile{Name: "a", Backend: "claude-code"}))

	got, err := backendsOf(reg, nil, nil)()
	require.NoError(t, err)
	assert.Equal(t, []local.BackendJSON{{Name: "claude-code", Templates: []local.BackendTemplateJSON{},
		Agents: []local.BackendAgentJSON{{Name: "a", State: "stopped"}}, Recipes: []string{}}}, got)

	_, err = backendsOf(reg, fileList{err: errors.New("unreadable")}, nil)()
	assert.ErrorContains(t, err, "unreadable", "a templates directory that does not read is the page's error")

	m := &temp.Manager{Recipes: func() (*recipe.Set, error) { return nil, errors.New("bad recipe") }}
	got, err = backendsOf(reg, nil, m)()
	require.NoError(t, err, "recipes that do not read leave the rest shown")
	assert.Len(t, got, 1)
}

func TestAnAgentFilesTemplateIsReadEvenWhenTheFileWouldNotBeSavedAsItIs(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600))
	}
	write("notes.yaml", "name: notes\nprofile: sonnet\ntags: [books]\n")
	write("reader.yaml", "name: reader\nprofile: sonnet\ntags: [carries-a-skill-in-no-source]\nworkdir: /nowhere\n")
	write("junk.yaml", "name: [\n")
	write("noprofile.yaml", "name: lost\n")
	write("noname.yaml", "profile: sonnet\n")
	write("README.md", "not an agent")

	got, err := (&profileFiles{dir: dir}).AgentTemplates()
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"notes": "sonnet", "reader": "sonnet"}, got, "a file that does not parse, or names no agent or no template, is left out")
}

func TestWhatABackendKeepsInAWorkingDirectoryIsNeverReadOut(t *testing.T) {
	assert.Contains(t, keptDirs, ".claude", "the adapter's directory reaches the file reader")
	wd := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(wd, ".claude"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(wd, ".claude", "settings.json"), []byte("{}"), 0o600))
	_, err := workfile.Read(wd, ".claude/settings.json", keptDirs, 1<<10)
	assert.ErrorIs(t, err, workfile.ErrNoFile)
}
