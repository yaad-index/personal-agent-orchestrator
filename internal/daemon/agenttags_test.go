package daemon

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/identity"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// TestATemporaryAgentReachesWhatItsNewTagCarriesFromItsNextCall pins ADR-0068
// point 7 for a temporary agent: what it reaches follows its tags at once.
func TestATemporaryAgentReachesWhatItsNewTagCarriesFromItsNextCall(t *testing.T) {
	url, _ := searchUpstream(t, "upstream-secret")
	t.Setenv(upstreamCredEnv, "upstream-secret")
	n := startNodeWith(t, map[string]string{"a": ""}, func(dir, script string, cfg *testConfig) {
		rdir := filepath.Join(dir, "profiles")
		require.NoError(t, os.MkdirAll(rdir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(rdir, "fake.yaml"), []byte(strings.ReplaceAll(goodProfileYAML("fake"), "@@SCRIPT@@", script)), 0o600))
		cfg.Orchestrator.ProfilesDir = rdir
		cfg.Orchestrator.MCPUpstreams = []config.MCPUpstream{{
			Name: "search", URL: url, CredentialEnv: upstreamCredEnv,
			Tools: map[string]config.UpstreamTool{"query": {Tags: []string{"ha"}, Risk: gate.RiskRead}},
		}}
		cfg.Orchestrator.Tags = map[string]config.Bundle{"ha": {Tools: []string{"search__query"}}}
	})
	ctx := context.Background()
	_, err := n.client.Spawn(ctx, "fake", "tmp-a", "")
	require.NoError(t, err)
	// The agent's session stays open, as a coding agent's does, and is told
	// when its tools change.
	changed := make(chan struct{}, 8)
	open, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, &mcp.ClientOptions{
		ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) { changed <- struct{}{} },
	}).Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: n.url + "/mcp", HTTPClient: &http.Client{Transport: bearerRT{agentToken(t, n, "tmp-a")}}, MaxRetries: -1,
	}, &mcp.ClientSessionOptions{ProtocolVersion: "2025-06-18"})
	require.NoError(t, err)
	t.Cleanup(func() { _ = open.Close() })
	assert.NotContains(t, toolNames(t, open), "search__query")

	out, err := n.client.ChangeAgentTags(ctx, "tmp-a", apitypes.TagChangeJSON{Add: []string{"ha"}})
	tags := out.Tags
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"fake", "ha"}, tags)
	select {
	case <-changed:
	case <-time.After(10 * time.Second):
		t.Fatal("the agent's open session was not told its tools changed")
	}
	assert.Contains(t, toolNames(t, open), "search__query", "it now carries ha")

	_, err = n.client.ChangeAgentTags(ctx, "tmp-a", apitypes.TagChangeJSON{Remove: []string{"ha"}})
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		return !strings.Contains(strings.Join(toolNames(t, mcpSession(t, n, agentToken(t, n, "tmp-a"))), ","), "search__query")
	}, 5*time.Second, 50*time.Millisecond, "and no longer once it is taken away")
}

func TestRetagChecksAgentOwner(t *testing.T) {
	reg := registry.New()
	require.NoError(t, reg.AddTemp(core.Profile{Name: "worker", User: "pat"}, registry.TempInfo{}))
	bundles := map[string]config.Bundle{"manage": {Node: "admin"}, "keys": {Node: "root"}, "private": {AdminOnly: true}}
	a := agentTagger{reg: reg, policy: access.TagPolicy{Person: tagPerson("owner", func() ([]identity.Subject, error) {
		return []identity.Subject{{Name: "pat"}, {Name: "owner"}, {Name: "admin", Operator: true}}, nil
	}), AdminOnly: func(tag string) bool { return bundles[tag].IsAdminOnly() }}}
	for tag := range bundles {
		_, err := a.ChangeAgentTags(t.Context(), "worker", apitypes.TagChangeJSON{Add: []string{tag}})
		require.ErrorContains(t, err, "requires an admin owner")
	}
	p, _, _ := reg.Lookup("worker")
	require.Empty(t, p.Tags)

	for _, user := range []string{"owner", "admin", ""} {
		name := "worker-" + user
		require.NoError(t, reg.AddTemp(core.Profile{Name: name, User: user}, registry.TempInfo{}))
		_, err := a.ChangeAgentTags(t.Context(), name, apitypes.TagChangeJSON{Add: []string{"manage"}})
		if user == "" {
			require.ErrorContains(t, err, "requires an admin owner")
			_, err = a.ChangeAgentTags(t.Context(), name, apitypes.TagChangeJSON{Add: []string{"ordinary", "keep"}})
			require.NoError(t, err)
			_, err = a.ChangeAgentTags(t.Context(), name, apitypes.TagChangeJSON{Remove: []string{"ordinary"}})
			require.NoError(t, err)
			updated, _, _ := reg.Lookup(name)
			require.Equal(t, []string{"keep"}, updated.Tags)
			continue
		}
		require.NoError(t, err)
		updated, _, _ := reg.Lookup(name)
		require.Contains(t, updated.Tags, "manage")
	}
}
