package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testRecipe = `name: researcher
description: reads and reports
profile:
  backend: claude-code
  startup:
    command: "run-agent {name}"
    ready_pattern: "READY>"
    ready_timeout: 30s
  transcript:
    format: harness-jsonl
workdir:
  files:
    README.md: hello
`

func recipeConfig(t *testing.T) (cfgPath, recipesDir string) {
	t.Helper()
	dir := t.TempDir()
	cfgPath = filepath.Join(dir, "pao.yaml")
	require.NoError(t, os.WriteFile(cfgPath, []byte("node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "profiles"), 0o700))
	return cfgPath, filepath.Join(dir, "state", "recipes")
}

func TestRecipesListShowsNameAndDescription(t *testing.T) {
	_, dir := recipeConfig(t)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "researcher.yaml"), []byte(testRecipe), 0o600))

	var out bytes.Buffer
	require.NoError(t, listRecipes(&out, dir))
	assert.Contains(t, out.String(), "researcher")
	assert.Contains(t, out.String(), "reads and reports")
}

func TestRecipesListOnNoDirIsEmptyNotAnError(t *testing.T) {
	var out bytes.Buffer
	require.NoError(t, listRecipes(&out, filepath.Join(t.TempDir(), "none")))
	assert.Empty(t, out.String())
}

func TestRecipesListShowsTheGoodRecipesAndFailsOnABrokenFile(t *testing.T) {
	_, dir := recipeConfig(t)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "researcher.yaml"), []byte(testRecipe), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "broken.yaml"), []byte("name: broken\n"), 0o600))

	var out bytes.Buffer
	err := listRecipes(&out, dir)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "broken.yaml")
	assert.Contains(t, out.String(), "researcher", "a broken file hides no other recipe")
}
