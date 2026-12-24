package daemon

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// caveatNode is a node's caveat source over reg, with the gate auto-allowing
// auto, cannot as why it cannot confine, and the agents in confined started
// confined. An agent's mode is the one the gate holds it to, as the node
// computes it.
func caveatNode(reg *registry.Registry, tags map[string]config.Bundle, auto map[gate.Risk]bool, cannot error, confined ...string) caveatSource {
	e := &egressPlane{confined: map[string]bool{}}
	for _, a := range confined {
		e.confined[a] = true
	}
	return caveatSource{reg: reg, settings: func() gate.Settings { return gate.Settings{AutoAllow: auto} }, cannotConfine: cannot,
		confined: e.confinedNow, mode: e.modeInEffect(modeOf(reg, fixed(config.Orchestrator{Tags: tags})))}
}

func caveatKeys(cs []local.CaveatJSON) []string {
	out := []string{}
	for _, c := range cs {
		out = append(out, c.Key)
	}
	return out
}

func agentCaveatKeys(out local.CaveatsJSON) map[string][]string {
	m := map[string][]string{}
	for _, a := range out.Agents {
		m[a.Agent] = caveatKeys(a.Caveats)
	}
	return m
}

func TestTheNodeWideCaveatsFollowTheGateAndConfinement(t *testing.T) {
	reg := registry.New()
	read := map[gate.Risk]bool{gate.RiskRead: true}

	out := caveatNode(reg, nil, read, nil).caveats()
	assert.Equal(t, []string{"shared-user", "reads-unasked"}, caveatKeys(out.Node), "the default gate lets reads through unasked")
	assert.Empty(t, out.Agents)

	out = caveatNode(reg, nil, map[gate.Risk]bool{}, nil).caveats()
	assert.Equal(t, []string{"shared-user"}, caveatKeys(out.Node), "with read not auto-allowed, reads are asked; the shared user always holds")

	out = caveatNode(reg, nil, map[gate.Risk]bool{gate.RiskRead: true, gate.RiskPrivate: true, gate.RiskShared: true}, nil).caveats()
	assert.Equal(t, []string{"shared-user", "reads-unasked", "risks-unasked"}, caveatKeys(out.Node))
	assert.Contains(t, out.Node[2].Means, "private, shared", "it names the risks that run unasked")

	out = caveatNode(reg, nil, map[gate.Risk]bool{gate.RiskPublic: true}, nil).caveats()
	assert.Equal(t, []string{"shared-user", "risks-unasked"}, caveatKeys(out.Node))

	out = caveatNode(reg, nil, read, errors.New("no user namespaces")).caveats()
	assert.Equal(t, []string{"shared-user", "reads-unasked", "cannot-confine"}, caveatKeys(out.Node))
	assert.Contains(t, out.Node[2].Means, "no user namespaces", "it says why")
	assert.Contains(t, out.Node[2].Means, "starts only a configured agent whose own file sets unconfined: true")

	assert.Contains(t, out.Node[2].Means, "no other agent, temporary agent or task one-off")

	for _, c := range out.Node {
		assert.NotEmpty(t, c.Title, c.Key)
		assert.NotEmpty(t, c.Means, c.Key)
		assert.NotEmpty(t, c.Remedy, c.Key)
	}
}

func TestAnAgentsCaveatsHoldExactlyWhenTheirConditionDoes(t *testing.T) {
	reg := registry.New()
	add := func(p core.Profile, running bool) {
		require.NoError(t, reg.Add(p))
		if running {
			require.NoError(t, reg.SetState(p.Name, core.Running))
		}
	}
	tags := map[string]config.Bundle{"careful": {Mode: core.ModeAuto}, "tight": {Mode: core.ModePlan}}
	add(core.Profile{Name: "quiet"}, false)                                                             // stopped, inherits nothing, ask
	add(core.Profile{Name: "heir", Inherit: []string{"instructions", "mcp"}}, false)                    // inherits, stopped
	add(core.Profile{Name: "heir-open", Inherit: []string{"skills"}}, true)                             // inherits, running unconfined
	add(core.Profile{Name: "open"}, true)                                                               // running unconfined, ask
	add(core.Profile{Name: "boxed"}, true)                                                              // running confined, ask
	add(core.Profile{Name: "auto", Mode: core.ModeAuto}, true)                                          // auto, confined
	add(core.Profile{Name: "auto-open", Mode: core.ModeAuto}, true)                                     // auto, not started confined: asked
	add(core.Profile{Name: "auto-stopped", Mode: core.ModeAuto}, false)                                 // auto, stopped
	add(core.Profile{Name: "skip", Mode: core.ModeSkip}, true)                                          // skip, confined
	add(core.Profile{Name: "careful", Mode: core.ModeSkip, Tags: []string{"careful"}}, true)            // auto from its tag, confined
	add(core.Profile{Name: "planned", Mode: core.ModeAuto, Tags: []string{"tight"}}, true)              // plan wins over auto, confined
	add(core.Profile{Name: "far", Node: "n-b", Inherit: []string{"memory"}, Mode: core.ModeSkip}, true) // another node's

	out := caveatNode(reg, tags, nil, nil, "boxed", "auto", "skip", "careful", "planned").caveats()
	assert.Equal(t, map[string][]string{
		"heir":      {"inherits"},
		"heir-open": {"inherits", "unconfined"},
		"open":      {"unconfined"},
		"auto":      {"mode-unasked"},
		"auto-open": {"unconfined"},
		"skip":      {"mode-unasked"},
		"careful":   {"mode-unasked"},
	}, agentCaveatKeys(out), "quiet, boxed, auto-stopped and planned have none, and far is its own node's")

	names := []string{}
	for _, a := range out.Agents {
		names = append(names, a.Agent)
	}
	assert.Equal(t, []string{"auto", "auto-open", "careful", "heir", "heir-open", "open", "skip"}, names, "listed by name")

	byAgent := map[string]local.CaveatJSON{}
	for _, a := range out.Agents {
		byAgent[a.Agent] = a.Caveats[0]
	}
	assert.Contains(t, byAgent["heir"].Means, "instructions, mcp", "it names what is inherited")
	assert.Contains(t, byAgent["auto"].Title, "Auto mode")
	assert.Contains(t, byAgent["skip"].Title, "Skip mode")
	assert.Contains(t, byAgent["careful"].Title, "Auto mode", "the mode in effect, narrowed by its tag")

	require.NoError(t, reg.SetState("open", core.Stopped))
	assert.NotContains(t, agentCaveatKeys(caveatNode(reg, tags, nil, nil).caveats()), "open", "a stopped agent runs nothing unconfined")
}

func TestTheCaveatsAreServedByTheNode(t *testing.T) {
	n := startNode(t, map[string]string{"a": ""})
	out, err := n.client.Caveats(context.Background())
	require.NoError(t, err)
	keys := caveatKeys(out.Node)
	assert.Contains(t, keys, "shared-user")
	assert.Contains(t, keys, "reads-unasked", "the default gate.auto_allow is read")
}
