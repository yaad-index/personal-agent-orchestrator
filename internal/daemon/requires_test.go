package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

// TestASpawnMissingARequiredTagIsRefused pins #613: an agent whose tags
// include one that requires a tag it does not carry is refused at spawn.
func TestASpawnMissingARequiredTagIsRefused(t *testing.T) {
	o := config.Orchestrator{Tags: map[string]config.Bundle{"github": {Requires: []string{"forge"}}, "forge": {}}}
	check := compiledBackends().tempProfileCheck(fixed(o))
	p := skilled("t", "", "github", "forge")
	p.Backend = "claude-code"
	require.NoError(t, check(p))
	p.Tags = []string{"github"}
	assert.ErrorContains(t, check(p), `tag "github" requires tag "forge"`)
}

// TestConfigCheckNotesATriggerWhoseAgentWouldMissARequiredTag pins #613:
// config check warns of a trigger whose task's agent would be refused, and
// counts the profile's tag among the tags its agent carries.
func TestConfigCheckNotesATriggerWhoseAgentWouldMissARequiredTag(t *testing.T) {
	path, _ := reloadNode(t, "tags:\n  github:\n    requires: [forge]\n  forge: {}\n  cc:\n    requires: [forge]\n")
	dir := filepath.Join(filepath.Dir(path), "triggers")
	require.NoError(t, os.Mkdir(dir, 0o700))
	task := "signal: {kind: call}\ntask: {title: t, description: d, done: d, profile: cc, tags: [%s]}\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "short.yaml"), fmt.Appendf(nil, task, "github"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "whole.yaml"), fmt.Appendf(nil, task, "github, forge"), 0o600))
	_, notes, err := CheckConfig(path)
	require.NoError(t, err, "a warning, not a refusal")
	assert.Contains(t, notes, `trigger "short" (triggers/short.yaml): its task's agent would be refused at spawn: tag "cc" requires tag "forge", tag "github" requires tag "forge"`)
	for _, n := range notes {
		assert.NotContains(t, n, `"whole"`)
	}
}

// TestATagListsTheTagsItRequiresAndThoseRequiringIt pins the Tags page's view
// of #613: each tag its requirements as configured, and who requires it.
func TestATagListsTheTagsItRequiresAndThoseRequiringIt(t *testing.T) {
	o := config.Orchestrator{Tags: map[string]config.Bundle{
		"github": {Requires: []string{"forge", "creds"}},
		"pr":     {Requires: []string{"forge"}},
		"forge":  {}, "creds": {},
	}}
	by := bundlesByName(t, o, nil, nil)
	assert.Equal(t, []string{"forge", "creds"}, by["github"].Requires)
	assert.Empty(t, by["github"].RequiredBy)
	assert.Equal(t, []string{"github", "pr"}, by["forge"].RequiredBy)
	assert.Equal(t, []string{"github"}, by["creds"].RequiredBy)
	assert.NotNil(t, by["creds"].Requires, "an empty list, not null")
}
