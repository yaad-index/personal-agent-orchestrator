package config

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
)

func TestFollowsNameFindsEveryGrantAndRuleKeyedOnTheName(t *testing.T) {
	cfg := &Config{
		Orchestrator: Orchestrator{
			Tags: map[string]Bundle{
				"readers": {Tools: []string{"notes__search", "barnotes__search"}},
				"strict": {Groups: map[string]DangerGroup{"w": {Level: "red", Tools: []string{"mcp__pao__notes__*"},
					Matches: []ToolMatch{{Tool: "pao.notes__write", Match: "delete"}}}}},
			},
			Gate: Gate{
				Groups:    map[string]DangerGroup{"proxied": {Level: "yellow", Tools: []string{"pao.*"}}},
				Levels:    Levels{Red: LevelSet{Tools: []string{"pao.notes__write"}}},
				AutoFloor: LevelSet{Tools: []string{"notes-old__x"}},
			},
		},
		Access: []AccessGrant{
			{Subject: "agent:bob", Kind: "tool", Name: "notes__search"},
			{Subject: "agent:bob", Kind: "tool", Name: "barnotes__search"},
			{Subject: "operator", Kind: "tool", Tag: "readers"},
		},
		People: []Person{{Name: "op", Tags: []string{"readers"}, Trusted: []gate.Rule{
			{Tool: "pao.notes__search", Effect: gate.EffectAllow},
			{Tool: "pao.other__x", Effect: gate.EffectAllow},
		}}},
	}
	got := strings.Join(FollowsName(cfg, "notes", []string{"search", "write"}), "\n")
	for _, want := range []string{
		"tag readers carries the tool notes__search",
		"tag strict's danger group w (red) names mcp__pao__notes__*",
		`names pao.notes__write for input matching "delete"`,
		"access grant: agent:bob may call notes__search",
		"person:op holds tag readers",
		"access grant: operator may use what tag readers carries",
		"the gate's danger group proxied (yellow) names pao.*",
		"the gate's red level names pao.notes__write",
		"op's remembered allow on pao.notes__search",
	} {
		assert.Contains(t, got, want)
	}
	assert.NotContains(t, got, "agent:bob may call barnotes__search", "a server whose name ends in this one's is another")
	assert.NotContains(t, got, "notes-old__x")
	assert.NotContains(t, got, "pao.other__x")
	assert.Empty(t, FollowsName(&Config{}, "notes", nil))
}

func TestAnMCPUpstreamChangeNeedsNodeRoot(t *testing.T) {
	before := &Config{Orchestrator: Orchestrator{MCPUpstreams: []MCPUpstream{{Name: "notes", URL: "https://a.example"}}}}
	after := &Config{Orchestrator: Orchestrator{MCPUpstreams: []MCPUpstream{{Name: "notes", URL: "https://b.example"}}}}
	tier, why := ChangeTier(before, after)
	assert.Equal(t, NodeRoot, tier)
	assert.Contains(t, why, "it changes the proxied MCP servers")
}

func TestAgentMCPUpstreamChangeWritesOnlyItsKey(t *testing.T) {
	pao, _ := folderNode(t, nil)
	write(t, pao, prevPaoNote+"\n\n# mine\n"+paoHead+"mcp_upstreams:\n  - name: notes\n    url: https://notes.example\n    tools: {q: {}}\n")
	s := NewStore(pao, Loader{}, nil)
	p, err := s.Propose(AgentMCPUpstreamChange(Create, "wiki", "url: https://wiki.example\ntools: {q: {}}\n"))
	require.NoError(t, err)
	assert.Equal(t, []string{KeyMCPUpstreams}, p.PaoKeys())
	tier, _ := p.Tier()
	assert.Equal(t, NodeRoot, tier)
	_, err = s.Apply(p)
	require.NoError(t, err)
	body := read(t, pao)
	assert.Equal(t, 1, strings.Count(body, paoMarker), "the earlier note is replaced, not kept beside")
	assert.NotContains(t, body, "gate: and secrets: keys of this file")
	assert.Contains(t, body, "# mine")
	cfg := mustLoad(t, pao)
	u, ok := cfg.Orchestrator.Upstream("wiki")
	require.True(t, ok)
	assert.Equal(t, "https://wiki.example", u.URL)

	_, err = s.Propose(AgentMCPUpstreamChange(Create, "my_server", "url: https://x.example\n"))
	require.ErrorContains(t, err, "no underscore")
	_, err = s.Propose(AgentMCPUpstreamChange(Replace, "wiki", "name: other\nurl: https://x.example\n"))
	require.ErrorContains(t, err, "does not match")
	_, err = s.Propose(AgentMCPUpstreamChange(Remove, "wiki", "url: https://x.example\n"))
	require.ErrorContains(t, err, "remove takes no definition")
	_, err = s.Propose(AgentMCPUpstreamChange(Replace, "missing", "url: https://x.example\n"))
	require.ErrorContains(t, err, "does not exist")
}
