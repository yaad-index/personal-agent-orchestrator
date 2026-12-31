package daemon

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// A tag change returns a line for each change to the agent's mounts that
// waits for its next restart, whether a tag is taken away or gained
// (ADR-0144).
func TestATagChangeSaysWhatWaitsForTheRestart(t *testing.T) {
	reg := registry.New()
	require.NoError(t, reg.AddTemp(core.Profile{Name: "t", Tags: []string{"data-rw", "docs"}}, registry.TempInfo{}))
	var asked [][]string
	a := agentTagger{reg: reg, announceMounts: func(agent string, tags []string) []string {
		assert.Equal(t, "t", agent)
		asked = append(asked, tags)
		return []string{"line for " + strings.Join(tags, ",")}
	}}
	out, err := a.ChangeAgentTags(context.Background(), "t", apitypes.TagChangeJSON{Add: []string{"books"}})
	require.NoError(t, err)
	assert.Equal(t, []string{"line for data-rw,docs,books"}, out.Mounts)
	out, err = a.ChangeAgentTags(context.Background(), "t", apitypes.TagChangeJSON{Remove: []string{"docs"}})
	require.NoError(t, err)
	assert.Equal(t, []string{"data-rw", "books"}, out.Tags)
	assert.Equal(t, []string{"line for data-rw,books"}, out.Mounts)
	assert.Len(t, asked, 2)
}

// A node that cannot confine an agent does not start one carrying a mount
// tag, and its start error names the tag (point 5).
func TestANodeDoesNotStartAnUnconfinedAgentCarryingAMountTag(t *testing.T) {
	n := startNodeWith(t, map[string]string{"a": ""}, func(_, _ string, cfg *testConfig) {
		cfg.Orchestrator.Tags = map[string]config.Bundle{"data": {Mounts: []config.TagMount{{Folder: "/srv/data", Mode: config.MountReadOnly}}}}
		cfg.Profiles[0].Tags = append(cfg.Profiles[0].Tags, "data")
	})
	err := n.client.AgentAction(context.Background(), "a", "start")
	assert.ErrorContains(t, err, "carries data, which mounts folders only into a sandboxed agent")
}

// fakeMountPlane stands for the egress plane's mounts.
type fakeMountPlane struct {
	pending   map[string][]egress.MountChange
	told      map[string]bool
	mounted   []egress.HeldMount
	leftovers []egress.Leftover
	cleaned   []egress.Leftover
	idle      []string
}

func (f *fakeMountPlane) PendingMounts(agent string, _ []string) []egress.MountChange {
	return f.pending[agent]
}

func (f *fakeMountPlane) AnnounceMounts(agent string, _ []string) []string {
	var out []string
	for _, c := range f.pending[agent] {
		if !f.told[c.Message(agent)] {
			f.told[c.Message(agent)] = true
			out = append(out, c.Message(agent))
		}
	}
	return out
}

func (f *fakeMountPlane) Mounted() []egress.HeldMount { return f.mounted }

func (f *fakeMountPlane) Leftovers(live func(string) bool) []egress.Leftover {
	f.idle = nil
	for _, a := range []string{"a", "b"} {
		if !live(a) {
			f.idle = append(f.idle, a)
		}
	}
	return f.leftovers
}

func (f *fakeMountPlane) Clean(ls []egress.Leftover) ([]egress.Leftover, error) {
	f.cleaned = ls
	return ls, nil
}

// The mounts view lists each running agent's mounts and the changes waiting
// in it, says each change once, as a reload does, and cleans the leftovers
// of agents that are not running.
func TestTheMountsViewListsAndCleans(t *testing.T) {
	reg := registry.New()
	require.NoError(t, reg.AddTemp(core.Profile{Name: "a", Tags: []string{"docs"}}, registry.TempInfo{}))
	require.NoError(t, reg.SetState("a", core.Running))
	require.NoError(t, reg.AddTemp(core.Profile{Name: "b"}, registry.TempInfo{}))
	removed := egress.MountChange{Kind: "remove", Tags: []string{"docs"}, Gone: true, Folder: "/srv/docs", At: "docs"}
	f := &fakeMountPlane{
		pending:   map[string][]egress.MountChange{"a": {removed}, "b": {removed}},
		told:      map[string]bool{},
		mounted:   []egress.HeldMount{{Agent: "a", Folder: "/srv/docs", At: "docs", Path: "/w/a/docs", Tags: []string{"docs"}}},
		leftovers: []egress.Leftover{{Kind: "mount point", Agent: "b", Path: "/w/b/docs"}},
	}
	v := mountView{reg: reg, plane: f}

	line := "Tag docs was removed. a keeps /srv/docs at docs until its next restart."
	assert.Equal(t, []string{line}, v.announce(), "only a running agent has changes waiting")
	assert.Empty(t, v.announce(), "each said once")

	m := v.Mounts("")
	assert.Equal(t, []apitypes.HeldMountJSON{{Agent: "a", Tags: []string{"docs"}, Folder: "/srv/docs", At: "docs", Path: "/w/a/docs", Mode: "ro"}}, m.Mounts)
	require.Len(t, m.Pending, 1)
	assert.Equal(t, line, m.Pending[0].Message)
	assert.Equal(t, []apitypes.LeftoverJSON{{Kind: "mount point", Agent: "b", Path: "/w/b/docs"}}, m.Leftovers)
	assert.Equal(t, []string{"b"}, f.idle, "only agents not running are looked in")
	assert.Empty(t, v.Mounts("b").Mounts)

	ms, lines := v.ofAgent("a")
	assert.Len(t, ms, 1)
	assert.Equal(t, []string{line}, lines)

	out, err := v.CleanMounts(m.Leftovers)
	require.NoError(t, err)
	assert.Len(t, out.Removed, 1)
	assert.Equal(t, f.leftovers, f.cleaned)
}

// A clean removes only the leftovers the operator approved, and of those
// only the ones that still are: one that became a leftover since is kept.
func TestTheMountsViewCleansOnlyTheApprovedLeftovers(t *testing.T) {
	reg := registry.New()
	a := egress.Leftover{Kind: "mount point", Agent: "a", Path: "/w/a/docs"}
	b := egress.Leftover{Kind: "mount point", Agent: "b", Path: "/w/b/docs"}
	gone := egress.Leftover{Kind: "record", Agent: "c", Path: "/run/c/held"}
	f := &fakeMountPlane{leftovers: []egress.Leftover{a, b}}
	v := mountView{reg: reg, plane: f}

	out, err := v.CleanMounts([]apitypes.LeftoverJSON{leftoverJSON(a), leftoverJSON(gone)})
	require.NoError(t, err)
	assert.Equal(t, []egress.Leftover{a}, f.cleaned, "b was not approved")
	assert.Equal(t, []apitypes.LeftoverJSON{leftoverJSON(a)}, out.Removed)
	assert.Equal(t, []string{"record of c is no longer a leftover, so it is left alone"}, out.Errors)

	f.cleaned = nil
	out, err = v.CleanMounts(nil)
	require.NoError(t, err)
	assert.Nil(t, f.cleaned, "nothing approved, nothing removed")
	assert.Empty(t, out.Removed)
}

// A reload that changes a tag's mounts says what waits in its report.
func TestAReloadReportSaysTheMountChangesWaiting(t *testing.T) {
	got := reloadReport(Reloaded{Applied: []string{"Tags"}, Mounts: []string{"Tag docs adds /srv/d at d. a is running, so the folder appears after its next restart."}})
	assert.Contains(t, got, "Tags changed.")
	assert.True(t, strings.HasSuffix(got, "\nTag docs adds /srv/d at d. a is running, so the folder appears after its next restart."))
}
