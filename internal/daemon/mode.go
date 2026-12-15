package daemon

import (
	"slices"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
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

// modeView is an agent's permission mode as the operator is shown it (ADR-0094
// point 6): its own, the one in effect, and the tags the one in effect is
// taken from where it is not its own. ok is false for an agent the node does
// not run.
func modeView(reg *registry.Registry, tags map[string]config.Bundle, confined func(agent string) bool) func(agent string) (local.AgentModeJSON, bool) {
	return func(agent string) (local.AgentModeJSON, bool) {
		p, _, ok := reg.Lookup(agent)
		if !ok {
			return local.AgentModeJSON{}, false
		}
		ms := []core.Mode{p.Mode}
		for _, t := range p.Tags {
			ms = append(ms, tags[t].Mode)
		}
		in := core.Narrowest(ms...)
		out := local.AgentModeJSON{Set: string(p.Mode), Mode: string(in), Unconfined: in.Confined() && !confined(agent)}
		if in != core.Narrowest(p.Mode) {
			for _, t := range p.Tags {
				if tags[t].Mode == in && !slices.Contains(out.From, t) {
					out.From = append(out.From, t)
				}
			}
		}
		return out, true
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

// floorOf is the node's deny-list for auto mode: pao's own and what the
// node's configuration adds (ADR-0104 point 3).
func floorOf(f config.AutoFloor) gate.Floor {
	out := gate.Floor{Tools: map[string]bool{}, Commands: map[string]bool{}}
	for _, c := range gate.DefaultDenyCommands {
		out.Commands[c] = true
	}
	for _, t := range f.Tools {
		out.Tools[t] = true
	}
	for _, c := range f.Commands {
		out.Commands[c] = true
	}
	return out
}

// loosens names a tag among tags that carries auto or skip mode: one only the
// operator may give an agent (ADR-0094 point 5, ADR-0104 point 2).
func loosens(bundles map[string]config.Bundle) func([]string) (string, bool) {
	return func(tags []string) (string, bool) {
		for _, t := range tags {
			if bundles[t].Mode.Confined() {
				return t, true
			}
		}
		return "", false
	}
}
