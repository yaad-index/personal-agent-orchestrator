package daemon

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/grants"
)

func TestTheSeedIsATagScopePerTagAndACellPerUntaggedAgent(t *testing.T) {
	profiles := []core.Profile{
		{Name: "a", Tags: []string{"home", "team"}},
		{Name: "b", Tags: []string{"team"}},
		{Name: "solo"},
	}
	seed := operatorSeed(profiles)
	op := access.Operator
	assert.Equal(t, []access.Grant{
		{Subject: op, Kind: access.ResourceAgent, Name: "solo"},
		{Subject: op, Kind: access.ResourceAgent, Tag: "home"},
		{Subject: op, Kind: access.ResourceAgent, Tag: "team"},
	}, seed, "tagged agents are reached by their tags, and only the untagged agent by name")
}

func TestTheSeedIsWrittenOnlyForANodeThatRanBeforeAndHasNoGrants(t *testing.T) {
	profiles := []core.Profile{{Name: "assistant", Tags: []string{"home"}}}
	open := func(p string) *grants.Store {
		s, err := grants.Open(p)
		require.NoError(t, err)
		return s
	}

	fresh := filepath.Join(t.TempDir(), "grants.json")
	require.NoError(t, compiledBackends().seedOperator(open(fresh), false, profiles))
	assert.NoFileExists(t, fresh, "a node that never ran starts with no grants")

	upgraded := filepath.Join(t.TempDir(), "grants.json")
	require.NoError(t, compiledBackends().seedOperator(open(upgraded), true, profiles))
	assert.Equal(t, grants.Document{Version: 1, Grants: []grants.Entry{{Subject: "operator", Kind: "agent", Tag: "home"}}}, open(upgraded).Document())

	s := open(upgraded)
	_, err := s.Remove(access.Grant{Subject: access.Operator, Kind: access.ResourceAgent, Tag: "home"})
	require.NoError(t, err)
	require.NoError(t, compiledBackends().seedOperator(open(upgraded), true, profiles))
	assert.Empty(t, open(upgraded).Document().Grants, "a revoked seed is not written back at the next start")
}
