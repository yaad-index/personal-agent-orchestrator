package gate

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// ViaMode is how an action the agent's permission mode decided is marked: never
// "operator", so a mode's allow never counts as the operator's answer
// (ADR-0094 point 2).
const ViaMode = "mode"

// Floor is what an agent in auto mode is still asked about, beyond the
// crossings the gate always holds back (ADR-0094 point 4).
type Floor struct {
	// Tools are tools, by name.
	Tools map[string]bool
	// Commands are programs, by name, a shell command runs.
	Commands map[string]bool
}

// LocalTool reports whether tool is an action of the agent's own, one of its
// backend's tools (ADR-0094 point 3). pao's actions, the exec tool and the
// upstream tools pao calls with its own credential among them, are not.
func LocalTool(tool string) bool {
	return !strings.HasPrefix(tool, "pao.")
}

// mode is the agent's permission mode for this call: ask for an action that is
// not its own (point 3), and for every action where no mode is configured.
// pao's tools on files are pao's acts, which reach what pao reaches, so auto
// mode does not let one through; but they write, so plan mode refuses them.
func (g *Gate) mode(req Request) core.Mode {
	if g.Mode == nil || req.Tool == action.ExecAction {
		return core.ModeAsk
	}
	m := core.Narrowest(g.Mode(req.Agent))
	if _, file := fileTools[req.Tool]; file && strings.HasPrefix(req.Tool, "pao.") {
		if m == core.ModePlan {
			return m
		}
		return core.ModeAsk
	}
	local := LocalTool
	if g.Local != nil {
		local = g.Local
	}
	if !local(req.Tool) {
		return core.ModeAsk
	}
	return m
}

// reads reports whether the action only reads (ADR-0090): a shell line of
// plain reads, or a tool a rule reads as a read that does not fetch this
// network's own addresses. It is what an agent in plan mode may do.
func (g *Gate) reads(ctx context.Context, req Request, act action.Action) bool {
	if req.Tool == action.ShellTool {
		return act.Refused == nil && action.ReadsOnly(act.Commands)
	}
	return g.Policy.Reads(req.Tool, act.Input) && g.onThisNetwork(ctx, req.Tool, act.Input) == ""
}

// planRefuses is the decision on an agent in plan mode's action that is not a
// read (ADR-0094 point 2).
func planRefuses() Decision {
	return Decision{Via: ViaMode, Reason: "the agent runs in plan mode, where only a read runs"}
}

// auto is the decision on an action nothing above decided, for an agent in
// auto mode: allowed, unless the floor holds it back (point 4), when the
// operator is asked as in ask mode. cmds are the shell line's commands, none
// for another tool.
func (g *Gate) auto(ctx context.Context, req Request, canon string, cmds []action.Command, remember func(Scope) error) Decision {
	if why := g.floor(ctx, req, canon, cmds); why != "" {
		req.Note = why
		return withNote(g.ask(ctx, req, canon, remember), why)
	}
	return Decision{Allow: true, Via: ViaMode, Reason: "the agent runs in auto mode"}
}

// namesPaos reports a path the action names in one of pao's own places: its
// configuration, its state, its agents' files (ADR-0094 point 4). A file
// tool's paths are read from its input. A shell line's are each command's
// script, arguments, redirections and environment values: what the parser
// resolved, since a line it could not resolve (a variable, a tilde, a glob, a
// substitution) never reaches auto mode. A relative path is taken from the
// working directory and from every directory a cd or pushd before it names,
// each, so a change of directory, run or not, never hides one.
func (g *Gate) namesPaos(req Request, cmds []action.Command) (string, bool) {
	if g.Paos == nil {
		return "", false
	}
	var paths []string
	if fields, ok := fileTools[req.Tool]; ok {
		var in map[string]json.RawMessage
		_ = json.Unmarshal(req.Input, &in)
		for _, f := range fields {
			var p string
			if json.Unmarshal(in[f], &p) == nil {
				paths = append(paths, p)
			}
		}
	}
	// "" is the working directory, which the node knows and the gate does not.
	from := []string{""}
	for _, c := range cmds {
		var named []string
		for _, a := range c.Args {
			named = append(named, a)
			if _, v, ok := strings.Cut(a, "="); ok {
				named = append(named, v)
			}
		}
		for _, e := range c.Env {
			named = append(named, e.Value)
		}
		for _, r := range c.Redirects {
			named = append(named, r.Target)
		}
		if c.Script != "" {
			named = append(named, c.Script)
		}
		var here []string
		for _, n := range named {
			here = append(here, under(from, n)...)
		}
		paths = append(paths, here...)
		switch filepath.Base(c.Binary) {
		case "cd", "pushd":
			from = append(from, here...)
			if len(c.Args) == 0 {
				if home, err := os.UserHomeDir(); err == nil {
					from = append(from, home)
				}
			}
		}
	}
	for _, p := range paths {
		if g.Paos(req.Agent, p) {
			return p, true
		}
	}
	return "", false
}

// under is p as named from each of the directories in from: p itself when it
// is absolute.
func under(from []string, p string) []string {
	if p == "" {
		return nil
	}
	if filepath.IsAbs(p) {
		return []string{filepath.Clean(p)}
	}
	out := make([]string, 0, len(from))
	for _, d := range from {
		out = append(out, filepath.Join(d, p))
	}
	return out
}

// floor says why auto mode does not let the action through unasked, or ""
// when it does. pao always holds back a command that crosses to another host,
// escalates privilege or runs through a wrapper, and a fetch of this network's
// own addresses; the node's floor adds tools and programs.
func (g *Gate) floor(ctx context.Context, req Request, canon string, cmds []action.Command) string {
	if g.Floor.Tools[req.Tool] {
		return "the node asks about " + req.Tool + " in auto mode too"
	}
	if why := g.onThisNetwork(ctx, req.Tool, canon); why != "" {
		return why
	}
	if p, ok := g.namesPaos(req, cmds); ok {
		return "it names " + p + ", one of pao's own places, which auto mode does not let through unasked"
	}
	for _, c := range cmds {
		switch {
		case c.Host != "" || c.User != "" || len(c.Hops) > 0:
			return "it reaches another host, which auto mode does not let through unasked"
		case c.Sudo || c.SudoUser != "":
			return "it escalates privilege, which auto mode does not let through unasked"
		case len(c.Via) > 0:
			return "it runs a command through another, which auto mode does not let through unasked"
		case g.Floor.Commands[filepath.Base(c.Binary)]:
			return "the node asks about " + filepath.Base(c.Binary) + " in auto mode too"
		}
	}
	return ""
}
