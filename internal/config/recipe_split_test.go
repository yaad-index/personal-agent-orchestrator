package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

const legacyRecipe = `name: researcher
description: reads and reports
profile:
  backend: claude-code
  # what it may touch
  tags: [research]
  levels:
    message: 2
  budget:
    floor: 5
  message_prefix: name
  startup:
    command: "run {name}"
    ready_pattern: READY
    ready_timeout: 30s
  transcript:
    format: claude-code
    path: "{workdir}/t.jsonl"
workdir:
  files:
    README.md: hello
`

func TestSplittingAnOldRecipeLiftsTheSpawnsOwnSettings(t *testing.T) {
	out, changed, err := SplitLegacyRecipe([]byte(legacyRecipe))
	require.NoError(t, err)
	require.True(t, changed)
	var r struct {
		Profile    map[string]any `yaml:"profile"`
		Tags       []string       `yaml:"tags"`
		Levels     map[string]int `yaml:"levels"`
		Budget     map[string]int `yaml:"budget"`
		Prefix     string         `yaml:"message_prefix"`
		Transcript struct {
			Path string `yaml:"path"`
		} `yaml:"transcript"`
	}
	require.NoError(t, yaml.Unmarshal(out, &r), string(out))
	assert.Equal(t, []string{"research"}, r.Tags)
	assert.Equal(t, map[string]int{"message": 2}, r.Levels)
	assert.Equal(t, map[string]int{"floor": 5}, r.Budget)
	assert.Equal(t, "name", r.Prefix)
	assert.Equal(t, "{workdir}/t.jsonl", r.Transcript.Path)
	for _, k := range []string{"tags", "levels", "budget", "message_prefix"} {
		assert.NotContains(t, r.Profile, k)
	}
	assert.Equal(t, map[string]any{"format": "claude-code"}, r.Profile["transcript"], "the format stays the template's")
	assert.Contains(t, string(out), "# what it may touch\ntags: [research]", "a comment goes with its setting")

	again, changed, err := SplitLegacyRecipe(out)
	require.NoError(t, err)
	assert.False(t, changed, "a converted recipe needs nothing moved")
	assert.Equal(t, out, again)

	_, _, err = SplitLegacyRecipe([]byte("name: r\nprofile:\n  backend: x\n  user: alice\n"))
	assert.ErrorContains(t, err, "profile.user has no place in a recipe")
	_, _, err = SplitLegacyRecipe([]byte("name: r\ntags: [a]\nprofile:\n  backend: x\n  tags: [b]\n"))
	assert.ErrorContains(t, err, "set both in profile and at the top level")
}

func TestMigrateConvertsRecipesInPlaceIncludingPulledSets(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pao.yaml")
	writeRaw(t, path, "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n")
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "profiles"), 0o755))
	top := filepath.Join(dir, "state", "recipes", "researcher.yaml")
	inSet := filepath.Join(dir, "state", "recipes", "someset", "writer.yaml")
	hidden := filepath.Join(dir, "state", "recipes", ".git", "x.yaml")
	writeRaw(t, top, legacyRecipe)
	writeRaw(t, inSet, legacyRecipe)
	writeRaw(t, hidden, legacyRecipe)

	done, err := Migrate(path)
	require.NoError(t, err)
	require.Len(t, done, 2)
	assert.Equal(t, inSet, done[1].Recipe)
	kept, err := os.ReadFile(top + ".pre-0065")
	require.NoError(t, err)
	assert.Equal(t, legacyRecipe, string(kept))
	b, err := os.ReadFile(hidden)
	require.NoError(t, err)
	assert.Equal(t, legacyRecipe, string(b), "a directory the node skips is left alone")

	again, err := Migrate(path)
	require.NoError(t, err)
	assert.Empty(t, again)
}

func TestATranscriptLeftEmptyByTheSplitIsDropped(t *testing.T) {
	out, changed, err := SplitLegacyRecipe([]byte("name: r\nprofile:\n  backend: x\n  transcript:\n    path: /p\n"))
	require.NoError(t, err)
	require.True(t, changed)
	assert.Equal(t, "name: r\nprofile:\n  backend: x\ntranscript:\n  path: /p\n", string(out), "no empty transcript left in the template")
}
