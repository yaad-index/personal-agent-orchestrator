package config

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const requiresHead = "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\ntags:\n"

func TestATagsRequiredTagsAreLoadedAndChecked(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "pao.yaml"), requiresHead+"  github:\n    requires: [forge, creds]\n  forge: {}\n  creds:\n    requires: [forge]\n  plain: {}\n")
	write(t, filepath.Join(dir, "profiles", "a.yaml"), ccTemplate)
	cfg, err := Load(filepath.Join(dir, "pao.yaml"))
	require.NoError(t, err)
	o := cfg.Orchestrator
	assert.Equal(t, []string{"forge", "creds"}, o.Tags["github"].Requires)

	assert.Empty(t, o.MissingRequired([]string{"github", "forge", "creds"}))
	assert.Empty(t, o.MissingRequired([]string{"plain", "forge", "undefined"}), "a tag requiring nothing, or not defined, needs nothing")
	assert.NoError(t, o.CheckTagsRequired(nil))
	assert.Equal(t, []string{`tag "creds" requires tag "forge"`, `tag "github" requires tag "forge"`}, o.MissingRequired([]string{"github", "creds", "github"}), "each line once, by tag")
	err = o.CheckTagsRequired([]string{"github"})
	if assert.Error(t, err) {
		assert.Contains(t, err.Error(), `tag "github" requires tag "forge", tag "github" requires tag "creds"`)
	}
}

func TestATagsRequiredTagsMustBeDefinedAndAcyclic(t *testing.T) {
	for name, c := range map[string]struct{ tags, want string }{
		"undefined":   {"  a:\n    requires: [nope]\n", `tags.a.requires: undefined tag "nope"`},
		"empty":       {"  a:\n    requires: ['']\n", "tags.a.requires[0]: a required tag must be named"},
		"itself":      {"  a:\n    requires: [a]\n", "tags.a.requires: a tag cannot require itself"},
		"twice":       {"  a:\n    requires: [b, b]\n  b: {}\n", `tags.a.requires: tag "b" is named twice`},
		"cycle":       {"  a:\n    requires: [b]\n  b:\n    requires: [c]\n  c:\n    requires: [a]\n", "a cycle (a requires b requires c requires a)"},
		"cycle below": {"  a:\n    requires: [b]\n  b:\n    requires: [c]\n  c:\n    requires: [b]\n", "a cycle (b requires c requires b)"},
	} {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "pao.yaml"), requiresHead+c.tags)
		write(t, filepath.Join(dir, "profiles", "a.yaml"), ccTemplate)
		_, err := Load(filepath.Join(dir, "pao.yaml"))
		if assert.Error(t, err, name) {
			assert.Contains(t, err.Error(), c.want, name)
		}
	}
}
