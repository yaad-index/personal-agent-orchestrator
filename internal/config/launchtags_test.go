package config

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestATagsLaunchToolsAndSandboxAreLoadedAndMerged(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "pao.yaml"), "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\ntags:\n  review:\n    launch_tools: [Grep, Glob]\n    sandbox: read-only\n  edit:\n    launch_tools: [Glob, Edit]\n    sandbox: workspace-write\n  plain: {}\n")
	write(t, filepath.Join(dir, "profiles", "a.yaml"), "name: a\nbackend: claude-code\n"+startup)
	cfg, err := Load(filepath.Join(dir, "pao.yaml"))
	require.NoError(t, err)
	o := cfg.Orchestrator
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
		write(t, filepath.Join(dir, "profiles", "a.yaml"), "name: a\nbackend: claude-code\n"+startup)
		_, err := Load(filepath.Join(dir, "pao.yaml"))
		if assert.Error(t, err, name) {
			assert.Contains(t, err.Error(), c.want, name)
		}
	}
}
