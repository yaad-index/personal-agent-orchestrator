package config

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

const compactable = "backend: claude-code\nstartup:\n  command: run\n  ready_pattern: R\n  ready_timeout: 5s\ntranscript:\n  format: claude-code\n"

func TestATemplateSaysHowItsBackendIsCompacted(t *testing.T) {
	p, err := ParseTemplate([]byte(compactable + "compact:\n  reader: claude-code\n  window: 200000\n  command: /compact\n"))
	require.NoError(t, err)
	assert.Equal(t, core.CompactHowTo{Reader: "claude-code", Window: 200000, Command: "/compact"}, p.Compact)

	_, err = ParseTemplate([]byte(compactable + "compact:\n  reader: other\n  window: 1\n  command: /compact\n"))
	assert.ErrorContains(t, err, `compact: reader "other" is not a context reader`)
	_, err = ParseTemplate([]byte(compactable + "compact:\n  reader: claude-code\n  command: /compact\n"))
	assert.ErrorContains(t, err, "compact: window must be positive")

	other := "backend: claude-code\ntranscript:\n  format: harness-jsonl\ncompact:\n  reader: claude-code\n  window: 1\n  command: /compact\n"
	_, err = ParseTemplate([]byte(other))
	assert.ErrorContains(t, err, `reads a "claude-code" transcript, but transcript.format is "harness-jsonl"`)

	_, err = ParseTemplate([]byte(compactable + "compact_policy:\n  ok: 50\n  must: 80\n"))
	require.Error(t, err, "a policy is the agent's, not the template's")
	assert.True(t, errors.Is(err, ErrLegacyProfile))
	assert.Contains(t, err.Error(), "compact_policy")
}

func TestAnAgentsCompactPolicyIsItsOwnAndNeedsACompactableTemplate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pao.yaml")
	writeRaw(t, path, "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n")
	writeRaw(t, filepath.Join(dir, "profiles", "cc.yaml"), compactable+"compact:\n  reader: claude-code\n  window: 200000\n  command: /compact\n")
	writeRaw(t, filepath.Join(dir, "profiles", "plain.yaml"), compactable)
	policy := "compact_policy:\n  ok: 60\n  must: 85\n  prep: write your notes\n"
	writeRaw(t, filepath.Join(dir, "agents", "a.yaml"), "name: a\nprofile: cc\ntranscript:\n  path: /t/a\n"+policy)
	writeRaw(t, filepath.Join(dir, "agents", "b.yaml"), "name: b\nprofile: plain\ntranscript:\n  path: /t/b\n")
	cfg, err := Load(path)
	require.NoError(t, err)
	require.Len(t, cfg.Profiles, 2)
	assert.Equal(t, core.CompactPolicy{OK: 60, Must: 85, Prep: "write your notes"}, cfg.Profiles[0].CompactPolicy)
	assert.False(t, cfg.Profiles[1].CompactPolicy.Set(), "an agent with no policy is never compacted")

	writeRaw(t, filepath.Join(dir, "agents", "b.yaml"), "name: b\nprofile: plain\ntranscript:\n  path: /t/b\n"+policy)
	_, err = Load(path)
	assert.ErrorContains(t, err, "compact_policy is set, but the template cannot be compacted", "refused at load, not when it would first apply")

	writeRaw(t, filepath.Join(dir, "agents", "b.yaml"), "name: b\nprofile: cc\ntranscript:\n  path: /t/b\ncompact_policy:\n  ok: 90\n  must: 80\n")
	_, err = Load(path)
	assert.ErrorContains(t, err, "compact_policy: ok 90 must be below must 80")

	templates, err := LoadTemplates(filepath.Join(dir, "profiles"))
	require.NoError(t, err)
	_, err = ParseAgent([]byte("name: c\nprofile: plain\ntranscript:\n  path: /t/c\n"+policy), templates, Orchestrator{})
	assert.ErrorContains(t, err, "the template cannot be compacted", "refused as an agent saved from the UI is checked")
}
