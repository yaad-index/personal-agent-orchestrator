package config

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestATagsLaunchToolsAndSandboxAreLoadedAndMerged(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "pao.yaml"), "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\ntags:\n  review:\n    launch_tools: [Grep, Glob]\n    sandbox: read-only\n  edit:\n    loopback: true\n    launch_tools: [Glob, Edit]\n    sandbox: workspace-write\n  plain: {}\n")
	write(t, filepath.Join(dir, "profiles", "a.yaml"), ccTemplate)
	cfg, err := Load(filepath.Join(dir, "pao.yaml"))
	require.NoError(t, err)
	o := cfg.Orchestrator
	assert.True(t, o.Loopback([]string{"plain", "edit", "undefined"}))
	assert.False(t, o.Loopback([]string{"loopback", "plain"}))
	assert.Equal(t, []string{"Edit", "Glob", "Grep"}, o.LaunchToolsOf([]string{"review", "edit", "plain", "undefined"}), "each tool once, sorted")
	assert.Empty(t, o.LaunchToolsOf([]string{"plain"}))
	modes := []string{"read-only", "workspace-write"}
	assert.Equal(t, "read-only", o.SandboxOf([]string{"review"}, modes))
	assert.Equal(t, "workspace-write", o.SandboxOf([]string{"edit", "plain"}, modes))
	assert.Equal(t, "read-only", o.SandboxOf([]string{"edit", "review"}, modes), "the least permissive wins")
	assert.Empty(t, o.SandboxOf([]string{"plain"}, modes))
}

func TestATagsLaunchToolsAndSandboxAreChecked(t *testing.T) {
	for name, c := range map[string]struct{ tags, want string }{
		"empty tool":   {"    launch_tools: ['']\n", "must be non-empty"},
		"comma":        {"    launch_tools: ['Bash,Read']\n", "no comma or line break"},
		"unknown mode": {"    sandbox: everything\n", "not a sandbox mode of any backend"},
	} {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "pao.yaml"), "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\ntags:\n  t:\n"+c.tags)
		write(t, filepath.Join(dir, "profiles", "a.yaml"), ccTemplate)
		_, err := Load(filepath.Join(dir, "pao.yaml"))
		if assert.Error(t, err, name) {
			assert.Contains(t, err.Error(), c.want, name)
		}
	}
}

func TestBundleEnv(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pao.yaml")
	write(t, path, `node: n1
profiles_dir: profiles
state_dir: state
token_env: PAO_TOKEN
tags:
  base:
    env: {FOO: bar, EMPTY: ""}
  extra:
    env: {FOO: "$HOME=literal", OTHER: value}
`)
	write(t, filepath.Join(dir, "profiles", "a.yaml"), ccTemplate)
	cfg, err := Load(path)
	require.NoError(t, err)
	o := cfg.Orchestrator
	for _, tags := range [][]string{{"base", "extra"}, {"extra", "undefined", "base", "extra"}} {
		assert.Equal(t, []string{"EMPTY=", "FOO=$HOME=literal", "OTHER=value"}, o.EnvOf(tags))
	}
	assert.Empty(t, o.EnvOf(nil))
	assert.Equal(t, []string{"EMPTY=", "FOO=bar"}, o.EnvOf([]string{"base"}))
}

func TestBundleEnvValidation(t *testing.T) {
	for name, value := range map[string]string{
		"bad-name": "x", "PAO_AGENT": "x", "HTTPS_PROXY": "x", "TOKEN": "x", "GOOD": "a\x00b",
	} {
		o := Orchestrator{
			Tags:    map[string]Bundle{"test": {Env: map[string]string{name: value}}},
			Secrets: []Secret{{Inject: &SecretInject{Env: "TOKEN"}}},
		}
		require.ErrorContains(t, (Loader{}).checkLaunchTags("pao.yaml", o), "tags.test.env", name)
	}
}

func TestMountEnvValidation(t *testing.T) {
	o := Orchestrator{Tags: map[string]Bundle{"dev": {Mounts: []TagMount{{Folder: "/srv/cache"}}, Env: map[string]string{"GOCACHE": "${mount:typo}/go"}}}}
	require.ErrorContains(t, (Loader{}).checkLaunchTags("pao.yaml", o), `tags.dev.env.GOCACHE: unknown mount "typo"`)
	got, err := ExpandMountEnv("$HOME:${mount:cache}:$${mount:missing}:${mount:cache}", map[string]string{"cache": "/dir/$HOME"}, nil)
	require.NoError(t, err)
	assert.Equal(t, "$HOME:/dir/$HOME:${mount:missing}:/dir/$HOME", got)
}
