package daemon

import (
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// modeOf is an agent's permission mode as it stands (ADR-0094): the most
// restrictive of the one its file sets and those of the tags it carries now
// (point 5), ask where none is set. An agent the node does not run asks.
func modeOf(reg *registry.Registry, tags map[string]config.Bundle) func(agent string) core.Mode {
	return func(agent string) core.Mode {
		p, _, ok := reg.Lookup(agent)
		if !ok {
			return core.ModeAsk
		}
		ms := []core.Mode{p.Mode}
		for _, t := range p.Tags {
			ms = append(ms, tags[t].Mode)
		}
		return core.Narrowest(ms...)
	}
}

// localTool is gate.LocalTool, less the agent's calls of pao's own tools at
// its hook, which pao judges again as its own act (ADR-0094 point 3).
func localTool(server string) func(string) bool {
	prefix := "mcp__" + server + "__"
	return func(tool string) bool {
		return gate.LocalTool(tool) && !strings.HasPrefix(tool, prefix)
	}
}

// floorOf is the node's floor for auto mode (ADR-0094 point 4).
func floorOf(f config.AutoFloor) gate.Floor {
	out := gate.Floor{Tools: map[string]bool{}, Commands: map[string]bool{}}
	for _, t := range f.Tools {
		out.Tools[t] = true
	}
	for _, c := range f.Commands {
		out.Commands[c] = true
	}
	return out
}

// loosens names a tag among tags that carries auto mode: one only the operator
// may give an agent (ADR-0094 point 5).
func loosens(bundles map[string]config.Bundle) func([]string) (string, bool) {
	return func(tags []string) (string, bool) {
		for _, t := range tags {
			if bundles[t].Mode == core.ModeAuto {
				return t, true
			}
		}
		return "", false
	}
}
