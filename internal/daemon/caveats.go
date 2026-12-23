package daemon

import (
	"fmt"
	"slices"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// caveatSource computes what pao does not enforce on this node, for the
// management UI's caveats page, from the state the node acts on: the gate's
// settings in effect, whether the node can confine, each agent's profile and
// state, whether its live session was started confined, and the mode the gate
// holds it to. The wording follows SECURITY.md and docs/permissions.md.
type caveatSource struct {
	reg *registry.Registry
	// settings are the gate's settings in effect (ADR-0120 point 4).
	settings func() gate.Settings
	// cannotConfine is why the node cannot confine; nil where it can.
	cannotConfine error
	// confined reports whether an agent's live session was started confined.
	confined func(agent string) bool
	// mode is the mode the gate holds an agent to: auto or skip only for a
	// session started confined (ADR-0097 point 4).
	mode func(agent string) core.Mode
}

// caveats are the node-wide caveats, then those of each of the node's own
// agents that has one now, by name. Another node's agents are that node's to
// list.
func (c caveatSource) caveats() local.CaveatsJSON {
	out := local.CaveatsJSON{Node: c.nodeCaveats(), Agents: []local.AgentCaveatsJSON{}}
	for _, a := range c.reg.All() {
		if a.Profile.Node != "" {
			continue
		}
		if cs := c.agentCaveats(a); len(cs) > 0 {
			out.Agents = append(out.Agents, local.AgentCaveatsJSON{Agent: a.Profile.Name, Caveats: cs})
		}
	}
	slices.SortFunc(out.Agents, func(x, y local.AgentCaveatsJSON) int { return strings.Compare(x.Agent, y.Agent) })
	return out
}

func (c caveatSource) nodeCaveats() []local.CaveatJSON {
	out := []local.CaveatJSON{{
		Key:    "shared-user",
		Title:  "Agents run as the node's user",
		Means:  "Anything the node's user can read, an agent allowed to run a command or open a file can read too, the node's environment, configuration and state, other agents' directories and environments and the local sockets included, so isolation between agents is cooperative.",
		Remedy: "Trust the agents on this node as far as the gate trusts them and no further; to separate them, run them under another user, in a container or in a virtual machine, which pao does not arrange.",
	}}
	auto := c.settings().AutoAllow
	if auto[gate.RiskRead] {
		out = append(out, local.CaveatJSON{
			Key:    "reads-unasked",
			Title:  "Reads are not asked",
			Means:  "gate.auto_allow includes read, so a tool call that only reads runs without a question, including a read of any file the node's user can read, pao's own state and, on Linux, a process's environment under /proc.",
			Remedy: "Set gate.auto_allow to a list without read to have reads asked too, at the cost of a question for every read.",
		})
	}
	var more []string
	for _, r := range []gate.Risk{gate.RiskPrivate, gate.RiskShared, gate.RiskPublic, gate.RiskDestructive} {
		if auto[r] {
			more = append(more, string(r))
		}
	}
	if len(more) > 0 {
		out = append(out, local.CaveatJSON{
			Key:    "risks-unasked",
			Title:  "More than reads run unasked",
			Means:  fmt.Sprintf("gate.auto_allow includes %s, so a call a policy rule rates at that risk runs without a question.", strings.Join(more, ", ")),
			Remedy: "Take the risks you want asked out of gate.auto_allow.",
		})
	}
	if c.cannotConfine != nil {
		out = append(out, local.CaveatJSON{
			Key:    "cannot-confine",
			Title:  "This node cannot confine agents",
			Means:  fmt.Sprintf("No agent here is started confined (%v): a task's agent runs unconfined, a task with a secret to inject is refused, and an agent in auto or skip mode is asked as in ask mode.", c.cannotConfine),
			Remedy: "Run pao where it can confine, which needs unprivileged user namespaces, and restart it.",
		})
	}
	return out
}

func (c caveatSource) agentCaveats(a registry.AgentView) []local.CaveatJSON {
	var out []local.CaveatJSON
	if len(a.Profile.Inherit) > 0 {
		out = append(out, local.CaveatJSON{
			Key:    "inherits",
			Title:  "Loads part of the node user's environment",
			Means:  fmt.Sprintf("Its profile inherits %s from the node's user (ADR-0025), and pao does not control what they carry: the instructions, tool endpoints and connected accounts in them reach this agent.", strings.Join(a.Profile.Inherit, ", ")),
			Remedy: "Take what it does not need out of the profile's inherit list, and check what the rest holds in the node user's home.",
		})
	}
	if a.State == core.Running && !c.confined(a.Profile.Name) {
		out = append(out, local.CaveatJSON{
			Key:    "unconfined",
			Title:  "Runs unconfined",
			Means:  "Its session was not started confined, so it sees every file the node's user sees, pao's state included, and nothing holds its network traffic to its own proxy.",
			Remedy: "An agent in auto or skip mode, a task's agent and a recipe's agent with a system policy start confined where the node can confine; otherwise the gate is its only control.",
		})
	}
	switch c.mode(a.Profile.Name) {
	case core.ModeAuto:
		out = append(out, local.CaveatJSON{
			Key:    "mode-unasked",
			Title:  "Auto mode runs green actions unasked",
			Means:  "It is in auto mode, so an action no deny or ask rule catches runs without a question when its level is green, which is read from the call's text and is a seatbelt, not a fence.",
			Remedy: "Set it to ask mode, or name what you want asked in a yellow or red group of gate.groups.",
		})
	case core.ModeSkip:
		out = append(out, local.CaveatJSON{
			Key:    "mode-unasked",
			Title:  "Skip mode runs green and yellow actions unasked",
			Means:  "It is in skip mode, so an action no deny or ask rule catches runs without a question when its level is green or yellow, which is read from the call's text and is a seatbelt, not a fence.",
			Remedy: "Set it to auto or ask mode, or name what you want asked in a red group of gate.groups.",
		})
	}
	return out
}
