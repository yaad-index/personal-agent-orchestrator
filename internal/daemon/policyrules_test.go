package daemon

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
)

func TestTheNodeListsThePolicyFilesAndTheTagsDenyAndAskRules(t *testing.T) {
	url, _ := searchUpstream(t, "upstream-secret")
	t.Setenv(upstreamCredEnv, "upstream-secret")
	n := startNodeWith(t, map[string]string{"a": ""}, func(_, _ string, cfg *config.Config) {
		require.NoError(t, os.MkdirAll(cfg.Orchestrator.StateDir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(cfg.Orchestrator.StateDir, "policy.json"), []byte(`[
			{"tool":"pao.search__query","match":"(?i)fridge","effect":"deny","source":"config"},
			{"tool":"pao.search__query","match":"^x$","effect":"allow","source":"operator"}
		]`), 0o600))
		cfg.Orchestrator.MCPUpstreams = []config.MCPUpstream{{
			Name: "search", URL: url, CredentialEnv: upstreamCredEnv,
			Tools: map[string]config.UpstreamTool{"query": {Risk: gate.RiskRead}},
		}}
		cfg.Orchestrator.Tags = map[string]config.Bundle{"ha": {Tools: []string{"search__query"},
			Policy: []config.BundleRule{{Tool: "search__query", Match: "garage", Effect: gate.EffectAsk}}}}
	})
	list, err := n.client.Fences(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []local.FenceJSON{
		{Tool: "pao.search__query", Match: "(?i)fridge", Effect: "deny", Source: "policy"},
		{Tool: "pao.search__query", Match: "garage", Effect: "ask", Source: "tag", Tag: "ha"},
	}, list.Rules)
}
