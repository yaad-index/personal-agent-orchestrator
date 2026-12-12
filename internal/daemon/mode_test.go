package daemon

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// TestAnAgentsModeDecidesWhatNothingElseDid runs ADR-0094 on a real node: an
// agent whose file sets auto runs its own uncovered action unasked, its
// fences still binding, and one that also carries a plan tag is held to the
// narrower mode. The node lists each agent's mode.
func TestAnAgentsModeDecidesWhatNothingElseDid(t *testing.T) {
	n := startNodeWith(t, map[string]string{"a": "", "b": ""}, func(_, _ string, cfg *config.Config) {
		cfg.Orchestrator.Tags = map[string]config.Bundle{"look-only": {Mode: core.ModePlan}}
		for i := range cfg.Profiles {
			cfg.Profiles[i].Mode = core.ModeAuto
			if cfg.Profiles[i].Name == "b" {
				cfg.Profiles[i].Tags = append(cfg.Profiles[i].Tags, "look-only")
			}
		}
	})
	ask := func(agent, tool, input string) gate.Decision {
		d, err := gate.Ask(context.Background(), n.gateSock, gate.Request{Agent: agent, Tool: tool, Input: json.RawMessage(input)})
		require.NoError(t, err)
		return d
	}

	d := ask("a", "Write", `{"file_path":"/tmp/elsewhere/x","content":"y"}`)
	assert.True(t, d.Allow)
	assert.Equal(t, gate.ViaMode, d.Via)
	d = ask("a", "Bash", `{"command":"make build"}`)
	assert.True(t, d.Allow)
	assert.Equal(t, gate.ViaMode, d.Via)

	d = ask("b", "Write", `{"file_path":"/tmp/elsewhere/x","content":"y"}`)
	assert.False(t, d.Allow, "a plan tag narrows an auto file")
	assert.Equal(t, gate.ViaMode, d.Via)
	d = ask("b", "Read", `{"file_path":"/etc/hostname"}`)
	assert.True(t, d.Allow, "plan reads")

	info, err := n.client.Node(context.Background())
	require.NoError(t, err)
	modes := map[string]string{}
	for _, a := range info.Agents {
		modes[a.Name] = a.Mode
	}
	assert.Equal(t, map[string]string{"a": "auto", "b": "plan"}, modes)
}

func TestModeOfIsTheNarrowestOfTheAgentsFileAndItsTagsNow(t *testing.T) {
	reg := registry.New()
	require.NoError(t, reg.Add(core.Profile{Name: "a", Tags: []string{"x"}, Mode: core.ModeAuto}))
	require.NoError(t, reg.Add(core.Profile{Name: "b", Tags: []string{"fast"}}))
	require.NoError(t, reg.Add(core.Profile{Name: "c"}))
	mode := modeOf(reg, map[string]config.Bundle{"fast": {Mode: core.ModeAuto}, "slow": {Mode: core.ModeAsk}, "x": {}})

	assert.Equal(t, core.ModeAuto, mode("a"))
	assert.Equal(t, core.ModeAuto, mode("b"), "a tag carries it")
	assert.Equal(t, core.ModeAsk, mode("c"), "none set asks")
	assert.Equal(t, core.ModeAsk, mode("nobody"))
	_, err := reg.SetTags("a", []string{"x", "slow"})
	require.NoError(t, err)
	assert.Equal(t, core.ModeAsk, mode("a"), "read afresh: a tag added narrows it")
}

func TestModeViewNamesTheTagsTheModeInEffectIsTakenFrom(t *testing.T) {
	reg := registry.New()
	require.NoError(t, reg.Add(core.Profile{Name: "own", Tags: []string{"x"}, Mode: core.ModeAuto}))
	require.NoError(t, reg.Add(core.Profile{Name: "narrowed", Tags: []string{"fast", "slow", "look", "look2"}, Mode: core.ModeAuto}))
	require.NoError(t, reg.Add(core.Profile{Name: "bytag", Tags: []string{"fast"}}))
	require.NoError(t, reg.Add(core.Profile{Name: "asks", Tags: []string{"slow"}}))
	view := modeView(reg, map[string]config.Bundle{"fast": {Mode: core.ModeAuto}, "slow": {Mode: core.ModeAsk}, "look": {Mode: core.ModePlan}, "look2": {Mode: core.ModePlan}, "x": {}})

	for agent, want := range map[string]local.AgentModeJSON{
		"own":      {Set: "auto", Mode: "auto"},
		"narrowed": {Set: "auto", Mode: "plan", From: []string{"look", "look2"}},
		"bytag":    {Mode: "auto", From: []string{"fast"}},
		"asks":     {Mode: "ask"},
	} {
		got, ok := view(agent)
		assert.True(t, ok)
		assert.Equal(t, want, got, agent)
	}
	_, ok := view("nobody")
	assert.False(t, ok)
}

func TestOnlyTheAgentsOwnToolsAreLocal(t *testing.T) {
	local := localTool("pao")
	assert.True(t, local("Write"))
	assert.True(t, local("mcp__other__tool"))
	assert.False(t, local("mcp__pao__send_message"), "the agent's call of pao's tool, judged again as pao's act")
	assert.False(t, local("pao.ha__turn_on"))
	assert.False(t, local("pao.exec"))
}

func TestATagCarryingAutoIsNamed(t *testing.T) {
	l := loosens(map[string]config.Bundle{"fast": {Mode: core.ModeAuto}, "slow": {Mode: core.ModePlan}})
	tag, ok := l([]string{"slow", "fast"})
	assert.True(t, ok)
	assert.Equal(t, "fast", tag)
	_, ok = l([]string{"slow", "other"})
	assert.False(t, ok, "a tag that narrows is not")
}

func TestPaosPlacesAreNamedFromTheWorkdirAndRealPaths(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	wd := filepath.Join(dir, "work")
	own := filepath.Join(state, "temp", "a")
	for _, d := range []string{state, wd, own} {
		require.NoError(t, os.MkdirAll(d, 0o700))
	}
	require.NoError(t, os.Symlink(state, filepath.Join(wd, "s")))
	reg := registry.New()
	require.NoError(t, reg.Add(core.Profile{Name: "a", Workdir: wd}))
	require.NoError(t, reg.Add(core.Profile{Name: "t", Workdir: own}))
	require.NoError(t, reg.Add(core.Profile{Name: "nowd"}))
	o := ownedFiles{roots: agentRoots(reg, ""), fences: func() []string { return []string{state} },
		workdir: func(agent string) string { p, _, _ := reg.Lookup(agent); return p.Workdir }}

	assert.True(t, o.Paos("a", filepath.Join(state, "policy.json")))
	assert.True(t, o.Paos("a", state))
	assert.True(t, o.Paos("a", "../state/policy.json"), "relative, from its workdir")
	assert.True(t, o.Paos("a", "s/policy.json"), "through a link")
	assert.False(t, o.Paos("a", "build/out.o"))
	assert.False(t, o.Paos("a", "/tmp/x"))
	assert.False(t, o.Paos("t", filepath.Join(own, "x")), "a temporary agent's own files inside pao's state")
	assert.True(t, o.Paos("t", filepath.Join(state, "temp", "other", "x")), "not another's")
	assert.True(t, o.Paos("nowd", "x"), "a relative path with no workdir to take it from is asked")
}
