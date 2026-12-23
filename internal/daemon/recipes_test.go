package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/recipe"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/temp"
)

const researcher = `name: researcher
description: reads and reports
profile:
  backend: claude-code
  account: team
  startup:
    command: run --allow {tools} --in {workdir}
    ready_pattern: R
    ready_timeout: 5s
  transcript:
    format: claude-code
tags: [books, plain]
tools: [Read, Grep]
workdir:
  git:
    url: https://user:secret@example.org/r.git
    ref: main
`

const scribe = `name: scribe
profile:
  backend: claude-code
  startup:
    command: run
    ready_pattern: R
    ready_timeout: 5s
  transcript:
    format: claude-code
account: own
transcript:
  path: /logs/{name}
workdir:
  files:
    notes/b.md: b
    a.md: a
`

func recipeFiles(t *testing.T, files map[string]string) (string, *temp.Manager) {
	t.Helper()
	dir := t.TempDir()
	for rel, text := range files {
		path := filepath.Join(dir, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
	}
	return dir, &temp.Manager{Recipes: func() (*recipe.Set, error) { return recipe.LoadDir(dir) }}
}

func TestARecipeShowsWhatItsAgentsRunOnCarryAndStartIn(t *testing.T) {
	dir, m := recipeFiles(t, map[string]string{"researcher.yaml": researcher, "pulled/scribe.yaml": scribe})
	o := config.Orchestrator{RecipesDir: dir, Tags: map[string]config.Bundle{
		"books": {Tools: []string{"neodb__search"}, Skills: []string{"shelve"}},
	}}
	reg := registry.New()
	require.NoError(t, reg.AddTemp(core.Profile{Name: "r-2", Backend: "claude-code"}, registry.TempInfo{Recipe: "researcher"}))
	require.NoError(t, reg.AddTemp(core.Profile{Name: "r-1", Backend: "claude-code"}, registry.TempInfo{Recipe: "researcher"}))
	require.NoError(t, reg.AddTemp(core.Profile{Name: "s-1", Backend: "claude-code"}, registry.TempInfo{Recipe: "scribe"}))
	require.NoError(t, reg.AddTemp(core.Profile{Name: "far-1", Backend: "claude-code", Node: "n2"}, registry.TempInfo{Recipe: "researcher"}))
	require.NoError(t, reg.Add(core.Profile{Name: "notes", Backend: "claude-code"}))
	get := recipeOf(fixed(o), reg, m)

	got, err := get("researcher")
	require.NoError(t, err)
	assert.Equal(t, local.RecipeDetailJSON{
		Name: "researcher", Description: "reads and reports", File: "researcher.yaml",
		Backend: "claude-code", Account: "team", Command: "run --allow {tools} --in {workdir}", Format: "claude-code",
		Tools: []string{"Read", "Grep"},
		Tags: []local.RecipeTagJSON{
			{Name: "books", Bundle: true, Tools: []string{"neodb__search"}, Skills: []string{"shelve"}},
			{Name: "plain", Tools: []string{}, Skills: []string{}},
		},
		Workdir: local.RecipeWorkdirJSON{Git: &local.RecipeGitJSON{URL: "https://xxxxx@example.org/r.git", Ref: "main"}, Files: []string{}},
		Agents:  []string{"r-1", "r-2"},
	}, got, "a credential in the clone URL is not shown; another node's agent of the same recipe name is not this recipe's")

	got, err = get("scribe")
	require.NoError(t, err)
	assert.Equal(t, filepath.Join("pulled", "scribe.yaml"), got.File, "relative to the recipes directory")
	assert.Equal(t, "own", got.Account, "the recipe's account over its template's")
	assert.Equal(t, "/logs/{name}", got.Transcript)
	assert.Nil(t, got.Workdir.Git)
	assert.Equal(t, []string{"a.md", "notes/b.md"}, got.Workdir.Files, "the names pushed, in order; never their contents")
	assert.Equal(t, []string{}, got.Tools)
	assert.Equal(t, []local.RecipeTagJSON{}, got.Tags)
	assert.Equal(t, []string{"s-1"}, got.Agents)

	_, err = get("nope")
	assert.ErrorIs(t, err, local.ErrNotFound)
	_, err = recipeOf(fixed(o), reg, nil)("researcher")
	assert.ErrorIs(t, err, local.ErrNotFound, "a node without recipes has none")
	_, err = recipeOf(fixed(o), reg, &temp.Manager{Recipes: func() (*recipe.Set, error) { return nil, errors.New("bad recipe") }})("researcher")
	require.Error(t, err)
	assert.NotErrorIs(t, err, local.ErrNotFound, "recipes that do not load are not a missing recipe")
}

func TestAClonesURLKeepsNoCredential(t *testing.T) {
	for in, want := range map[string]string{
		"https://example.org/r.git":             "https://example.org/r.git",
		"https://tok@example.org/r.git":         "https://xxxxx@example.org/r.git",
		"https://u:p@example.org/r.git":         "https://xxxxx@example.org/r.git",
		"git@github.com:owner/repo.git":         "git@github.com:owner/repo.git",
		"ssh://git:pw@example.org:22/r.git":     "ssh://xxxxx@example.org:22/r.git",
		"https://u:p@example.org/%zz-not-a-url": "https://xxxxx@example.org/%zz-not-a-url",
		"https://example.org/a@b":               "https://example.org/a@b",
		"https://u:p@ss@example.org/r.git":      "https://xxxxx@example.org/r.git",
		"https://example.org?u=a@b":             "https://example.org?u=a@b",
		"https://example.org#a@b":               "https://example.org#a@b",
		"file:///srv/r.git":                     "file:///srv/r.git",
	} {
		assert.Equal(t, want, hideUserInfo(in), in)
	}
}
