package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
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

// TestARetagMissingARequiredTagIsRefused pins #613 for a running agent: a
// tag change that would leave it carrying a tag without the tag it requires
// is refused before its record or its live tags change.
func TestARetagMissingARequiredTagIsRefused(t *testing.T) {
	reg := registry.New()
	p := core.Profile{Name: "worker", Backend: "claude-code", Tags: []string{"github", "forge"}}
	require.NoError(t, reg.AddTemp(p, registry.TempInfo{}))
	o := config.Orchestrator{Tags: map[string]config.Bundle{"github": {Requires: []string{"forge"}}, "forge": {}}}
	var kept [][]string
	a := agentTagger{reg: reg, required: requiredIn(fixed(o)), retag: func(_ string, tags []string) error { kept = append(kept, tags); return nil }}

	_, err := a.ChangeAgentTags(t.Context(), p.Name, apitypes.TagChangeJSON{Remove: []string{"forge"}})
	require.ErrorIs(t, err, apitypes.ErrBadRequest)
	assert.ErrorContains(t, err, `tag "github" requires tag "forge"`)
	assert.Empty(t, kept, "the record is not rewritten")
	got, _, _ := reg.Lookup(p.Name)
	assert.Equal(t, []string{"github", "forge"}, got.Tags, "the live tags are unchanged")

	_, err = a.ChangeAgentTags(t.Context(), p.Name, apitypes.TagChangeJSON{Remove: []string{"github", "forge"}})
	require.NoError(t, err, "removing both leaves nothing missing")
	assert.Equal(t, [][]string{{}}, kept)
}
