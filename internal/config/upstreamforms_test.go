package config

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAnUpstreamsFormsNameTwoDifferentAnswers(t *testing.T) {
	up := func(f *UpstreamForms) MCPUpstream {
		return MCPUpstream{URL: "https://mcp.example", Forms: f, Tools: map[string]UpstreamTool{"q": {}}}
	}
	assert.NoError(t, checkUpstreamWay(up(&UpstreamForms{Allow: "ALLOW_ONCE", Deny: "DENY_ONCE"})))
	assert.NoError(t, checkUpstreamWay(up(nil)))
	for _, f := range []*UpstreamForms{{Allow: "ALLOW_ONCE"}, {Deny: "DENY_ONCE"}, {Allow: "X", Deny: "X"}} {
		err := checkUpstreamWay(up(f))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "forms must name the server's answer to allow one call and its answer to refuse it")
	}
}

func TestAnUpstreamsFormsAreLoaded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pao.yaml")
	write(t, path, "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n"+
		"mcp_upstreams:\n  - name: cal\n    url: https://cal.example\n    tools: {q: {}}\n    forms: {allow: ALLOW_ONCE, deny: DENY_ONCE}\n")
	cfg, err := Load(path)
	require.NoError(t, err)
	require.NotNil(t, cfg.Orchestrator.MCPUpstreams[0].Forms)
	assert.Equal(t, UpstreamForms{Allow: "ALLOW_ONCE", Deny: "DENY_ONCE"}, *cfg.Orchestrator.MCPUpstreams[0].Forms)
}
