package daemon

import (
	"slices"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// modeOf is an agent's permission mode as it stands (ADR-0094): the most
// restrictive of the one its file sets and those of the tags it carries now
// (point 5), ask where none is set. An agent the node does not run asks.
func modeOf(reg *registry.Registry, o orchestrator) func(agent string) core.Mode {
	return func(agent string) core.Mode {
		tags := o().Tags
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
func modeView(reg *registry.Registry, o orchestrator, confined func(agent string) bool) func(agent string) (apitypes.AgentModeJSON, bool) {
	return func(agent string) (apitypes.AgentModeJSON, bool) {
		tags := o().Tags
		p, _, ok := reg.Lookup(agent)
		if !ok {
			return apitypes.AgentModeJSON{}, false
		}
		ms := []core.Mode{p.Mode}
		for _, t := range p.Tags {
			ms = append(ms, tags[t].Mode)
		}
		in := core.Narrowest(ms...)
		out := apitypes.AgentModeJSON{Set: string(p.Mode), Mode: string(in), Unconfined: in.Confined() && !confined(agent)}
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

// rejudged reports whether a tool is the agent's call of one of pao's own
// tools at its hook, which pao judges again as its own act: the hook passes it,
// and that judgement decides it by its level and the agent's mode (ADR-0105
// point 3).
func rejudged(server string) func(string) bool {
	prefix := action.MCPToolPrefix(server)
	return func(tool string) bool { return strings.HasPrefix(tool, prefix) }
}

// loosens names a tag among tags that carries auto or skip mode: one only the
// operator may give an agent (ADR-0094 point 5, ADR-0104 point 2).
func loosens(o orchestrator) func([]string) (string, bool) {
	return func(tags []string) (string, bool) {
		bundles := o().Tags
		for _, t := range tags {
			if bundles[t].Mode.Confined() {
				return t, true
			}
		}
		return "", false
	}
}
