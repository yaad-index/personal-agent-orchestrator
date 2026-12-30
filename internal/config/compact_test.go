package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

const compactable = "backend: claude-code\nstartup:\n  command: run\n  ready_pattern: R\n  ready_timeout: 5s\ntranscript:\n  format: claude-code\n"

func TestATemplateSaysHowItsBackendIsCompacted(t *testing.T) {
	p, err := DecodeProfileFields([]byte(compactable + "compact:\n  reader: claude-code\n  window: 200000\n  command: /compact\n"))
	require.NoError(t, err)
	assert.Equal(t, core.CompactHowTo{Reader: "claude-code", Window: 200000, Command: "/compact"}, p.Compact)

	_, err = DecodeProfileFields([]byte(compactable + "compact:\n  reader: other\n  window: 1\n  command: /compact\n"))
	assert.ErrorContains(t, err, `compact: reader "other" is not a context reader`)
	_, err = DecodeProfileFields([]byte(compactable + "compact:\n  reader: claude-code\n  command: /compact\n"))
	assert.ErrorContains(t, err, "compact: window must be positive")

	other := "backend: claude-code\ntranscript:\n  format: harness-jsonl\ncompact:\n  reader: claude-code\n  window: 1\n  command: /compact\n"
	_, err = DecodeProfileFields([]byte(other))
	assert.ErrorContains(t, err, `reads a "claude-code" transcript, but transcript.format is "harness-jsonl"`)

	_, err = DecodeProfileFields([]byte(compactable + "compact_policy:\n  ok: 50\n  must: 80\n"))
	require.NoError(t, err)
}

// An agent's compact policy needs a template that can be compacted: it is
// refused when the profile it is started from is checked, not when it would
// first apply.
func TestACompactPolicyNeedsACompactableTemplate(t *testing.T) {
	agent := "name: a\n" + compactable + "  path: /t/a\n"
	policy := "compact_policy:\n  ok: 60\n  must: 85\n  prep: write your notes\n"
	how := "compact:\n  reader: claude-code\n  window: 200000\n  command: /compact\n"

	p, err := ParseProfile([]byte(agent+how+policy), Orchestrator{})
	require.NoError(t, err)
	assert.Equal(t, core.CompactPolicy{OK: 60, Must: 85, Prep: "write your notes"}, p.CompactPolicy)
	p, err = ParseProfile([]byte(agent), Orchestrator{})
	require.NoError(t, err)
	assert.False(t, p.CompactPolicy.Set(), "an agent with no policy is never compacted")

	_, err = ParseProfile([]byte(agent+policy), Orchestrator{})
	assert.ErrorContains(t, err, "compact_policy is set, but the profile cannot be compacted")
	_, err = ParseProfile([]byte(agent+how+"compact_policy:\n  ok: 90\n  must: 80\n"), Orchestrator{})
	assert.ErrorContains(t, err, "compact_policy: ok 90 must be below must 80")
}
