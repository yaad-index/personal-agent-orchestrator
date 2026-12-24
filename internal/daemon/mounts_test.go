package daemon

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// A tag change that takes a tag away asks for the agent's folders back with
// the tags it keeps; one that only adds does not (point 6).
func TestATagLostTakesItsFoldersBack(t *testing.T) {
	reg := registry.New()
	require.NoError(t, reg.AddTemp(core.Profile{Name: "t", Tags: []string{"data-rw", "docs"}}, registry.TempInfo{}))
	var got [][]string
	a := agentTagger{reg: reg, unmount: func(_ context.Context, agent string, tags []string) {
		assert.Equal(t, "t", agent)
		got = append(got, tags)
	}}
	_, err := a.ChangeAgentTags(context.Background(), "t", local.TagChangeJSON{Add: []string{"books"}})
	require.NoError(t, err)
	assert.Empty(t, got, "a tag gained takes nothing back")
	_, err = a.ChangeAgentTags(context.Background(), "t", local.TagChangeJSON{Remove: []string{"docs"}})
	require.NoError(t, err)
	assert.Equal(t, [][]string{{"data-rw", "books"}}, got)
}

// A node that cannot confine an agent does not start one carrying a mount
// tag, and its start error names the tag (point 5).
func TestANodeDoesNotStartAnUnconfinedAgentCarryingAMountTag(t *testing.T) {
	n := startNodeWith(t, map[string]string{"a": ""}, func(_, _ string, cfg *config.Config) {
		cfg.Orchestrator.Tags = map[string]config.Bundle{"data": {Mounts: []config.TagMount{{Folder: "/srv/data", Mode: config.MountReadOnly}}}}
		cfg.Profiles[0].Tags = append(cfg.Profiles[0].Tags, "data")
	})
	err := n.client.AgentAction(context.Background(), "a", "start")
	assert.ErrorContains(t, err, "carries data, which mounts folders only into a sandboxed agent")
}
