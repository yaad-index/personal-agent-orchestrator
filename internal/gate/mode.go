package gate

import (
	"context"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// ViaMode is how an action the agent's permission mode decided is marked: never
// "operator", so a mode's allow never counts as the operator's answer
// (ADR-0094 point 2).
const ViaMode = "mode"

// Floor is the node's deny-list: what an agent in auto mode is refused, not
// asked (ADR-0104 point 3).
type Floor struct {
	// Tools are tools, by name.
	Tools map[string]bool
	// Commands are programs a shell command runs on this node, by name or by
	// a pattern on the name ("mkfs.*").
	Commands map[string]bool
}

// DefaultDenyCommands are the programs that destroy a disk or a host, which
// auto mode refuses on every node (ADR-0104 point 3).
var DefaultDenyCommands = []string{"mkfs", "mkfs.*", "wipefs", "fdisk", "sfdisk", "parted", "dd", "shutdown", "reboot", "poweroff", "halt"}

// privilege are the programs that raise privilege, which no mode lets run on
// this node (ADR-0104 point 4).
var privilege = []string{"sudo", "su", "doas", "pkexec"}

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

// loose is the decision on an action nothing above decided, for an agent in
// auto or skip mode: allowed, unless it is auto and the action is a tool or
// runs a program on this node that the deny-list names, when it is refused
// (ADR-0104 points 2 and 3). cmds are the shell line's commands, none for
// another tool; line is the text of a shell line pao could not resolve.
func (g *Gate) loose(req Request, mode core.Mode, cmds []action.Command, line string) Decision {
	if mode == core.ModeAuto {
		if g.Floor.Tools[req.Tool] {
			return Decision{Via: ViaMode, Reason: "the node refuses " + req.Tool + " in auto mode"}
		}
		if name, ok := runsHere(cmds, line, g.Floor.denies); ok {
			return Decision{Via: ViaMode, Reason: "the node refuses " + name + " in auto mode"}
		}
		return Decision{Allow: true, Via: ViaMode, Reason: "the agent runs in auto mode"}
	}
	return Decision{Allow: true, Via: ViaMode, Reason: "the agent runs in skip mode"}
}

// denies reports whether the deny-list names the program name.
func (f Floor) denies(name string) bool {
	if f.Commands[name] {
		return true
	}
	for p := range f.Commands {
		if ok, _ := path.Match(p, name); ok {
			return true
		}
	}
	return false
}

// raisesPrivilege says why a shell line is refused for raising privilege on
// this node, in every mode, or "" when it does not (ADR-0104 point 4). act is
// the line as pao read it.
func raisesPrivilege(act action.Action) string {
	line := ""
	if act.Refused != nil {
		line = act.Input
	}
	escalates := func(name string) bool { return slices.Contains(privilege, name) }
	for _, c := range act.Commands {
		if local(c) && (c.Sudo || c.SudoUser != "") {
			return "it raises privilege on this node, which no agent does"
		}
	}
	if name, ok := runsHere(act.Commands, line, escalates); ok {
		return "it runs " + name + " on this node, which no agent does"
	}
	return ""
}

// runsHere names a program a shell line runs on this node that match reports,
// itself or a wrapper around it. For a line pao could not resolve, given as
// line, each word of its text is taken as a program.
func runsHere(cmds []action.Command, line string, match func(string) bool) (string, bool) {
	for _, c := range cmds {
		if !local(c) {
			continue
		}
		if b := filepath.Base(c.Binary); match(b) {
			return b, true
		}
		for _, w := range c.Via {
			if b := filepath.Base(w.Name); match(b) {
				return b, true
			}
		}
	}
	here, _ := atSSH(line)
	for _, w := range here {
		if b := filepath.Base(w); match(b) {
			return b, true
		}
	}
	return "", false
}

// sends says why a shell line is put to the operator for what it runs on
// another host, in every mode, or "" when it runs nothing there that the
// deny-list or the privilege programs name (ADR-0104 point 7). For a line pao
// could not resolve, the words after its first ssh are checked.
func (g *Gate) sends(act action.Action) string {
	risky := func(name string) bool { return g.Floor.denies(name) || slices.Contains(privilege, name) }
	for _, c := range act.Commands {
		if local(c) {
			continue
		}
		where := c.Host
		if c.User != "" {
			where = c.User + "@" + c.Host
		}
		if c.Sudo || c.SudoUser != "" {
			return "it raises privilege on " + where
		}
		if b := filepath.Base(c.Binary); risky(b) {
			return "it runs " + b + " on " + where
		}
		for _, w := range c.Via {
			if b := filepath.Base(w.Name); risky(b) {
				return "it runs " + b + " on " + where
			}
		}
	}
	if act.Refused == nil {
		return ""
	}
	_, there := atSSH(act.Input)
	for _, w := range there {
		if b := filepath.Base(w); risky(b) {
			return "it may run " + b + " on another host"
		}
	}
	return ""
}

// atSSH splits a line's words at its first ssh: those before it, run on this
// node, and those after it, which may be sent to another host.
func atSSH(line string) (here, there []string) {
	ws := words(line)
	for i, w := range ws {
		if filepath.Base(w) == "ssh" {
			return ws[:i], ws[i+1:]
		}
	}
	return ws, nil
}

// local reports whether c runs on this node.
func local(c action.Command) bool {
	return c.Host == "" && c.User == "" && len(c.Hops) == 0
}

// words are the words of a shell line's text, split at blanks and at the
// shell's operators and quotes.
func words(line string) []string {
	return strings.FieldsFunc(line, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune(";|&()<>{}`'\"$=\\", r)
	})
}
