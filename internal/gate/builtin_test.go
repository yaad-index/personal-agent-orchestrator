package gate

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSetBuiltinReplacesOnlyTheBuiltinRules(t *testing.T) {
	path := writePolicy(t, `[{"tool":"mcp__pao__exec","effect":"deny"}]`)
	p, err := LoadPolicy(path, Rule{Tool: "mcp__pao__list_agents", Effect: EffectAllow})
	require.NoError(t, err)
	_, ok := p.Lookup("mcp__pao__exec", "{}")
	require.True(t, ok)
	r, _ := p.Lookup("mcp__pao__exec", "{}")
	assert.Equal(t, EffectDeny, r.Effect)
	r, ok = p.Lookup("mcp__pao__list_agents", "{}")
	require.True(t, ok)
	assert.Equal(t, "builtin", r.Source)

	require.NoError(t, p.SetBuiltin(Rule{Tool: "mcp__pao__exec", Effect: EffectAllow}, Rule{Tool: "mcp__pao__send", Effect: EffectAllow}))
	r, _ = p.Lookup("mcp__pao__exec", "{}")
	assert.Equal(t, EffectDeny, r.Effect, "a stored deny still comes before a builtin allow")
	_, ok = p.Lookup("mcp__pao__list_agents", "{}")
	assert.False(t, ok, "a builtin rule the new set does not hold is gone")
	r, ok = p.Lookup("mcp__pao__send", "{}")
	require.True(t, ok)
	assert.Equal(t, "builtin", r.Source)
	_, ok = p.Lookup("Read", "{}")
	assert.True(t, ok, "the read-only tools stay")

	require.NoError(t, p.Remember("mcp__pao__send", `{"x":1}`))
	r, _ = p.Lookup("mcp__pao__send", `{"x":1}`)
	assert.Equal(t, "operator", r.Source, "a remembered rule goes before the builtin ones")
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.NotContains(t, string(b), "builtin", "builtin rules are never stored")

	assert.Error(t, p.SetBuiltin(Rule{Tool: "x", Match: "("}), "a rule that does not compile changes nothing")
	_, ok = p.Lookup("mcp__pao__send", "{}")
	assert.True(t, ok)
}
