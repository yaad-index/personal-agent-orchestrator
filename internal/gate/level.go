package gate

import (
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// Level is how dangerous an action is (ADR-0105 point 1): green is no risk,
// yellow some risk, red outright dangerous.
type Level int

const (
	// Green is an action in neither the yellow nor the red set.
	Green Level = iota
	// Yellow is an action the node's yellow set names.
	Yellow
	// Red is an action the node's red set names.
	Red
)

func (l Level) String() string {
	switch l {
	case Yellow:
		return "yellow"
	case Red:
		return "red"
	}
	return "green"
}

// Set is one level's members: tools by name, and programs a command runs, each
// by name or by a pattern on the name ("mkfs.*").
type Set struct {
	Tools    map[string]bool
	Commands map[string]bool
}

// Levels are the node's yellow and red sets (ADR-0105 point 6). An action in
// neither is green.
type Levels struct {
	Yellow Set
	Red    Set
}

// DefaultRedCommands are the programs pao puts in the red set on every node:
// those that destroy a disk or a host (ADR-0105 point 6). The programs that
// raise privilege are red on every node whatever the set holds, and rm with -r
// and -f is red by its arguments.
var DefaultRedCommands = []string{
	"mkfs", "mkfs.*", "wipefs", "fdisk", "sfdisk", "parted", "dd", "shutdown", "reboot", "poweroff", "halt",
}

// DefaultRedTools are pao's control-plane operations, red on every node
// (ADR-0105 points 3 and 6).
var DefaultRedTools = []string{
	"pao.spawn", "pao.kill", "pao.create_operator_task", "pao.set_operator_trigger", "pao.fire_trigger",
}

// DefaultYellowTools are pao's own writes that are not its control plane,
// yellow on every node (ADR-0105 point 6).
var DefaultYellowTools = []string{
	"pao.route", "pao.create_task", "pao.edit_task", "pao.cancel_task", "pao.comment_task", "pao.accept_task", "pao.release_task",
}

// DefaultLevels are the sets with pao's own members and nothing more.
func DefaultLevels() Levels {
	l := Levels{Yellow: Set{Tools: map[string]bool{}, Commands: map[string]bool{}}, Red: Set{Tools: map[string]bool{}, Commands: map[string]bool{}}}
	for _, c := range DefaultRedCommands {
		l.Red.Commands[c] = true
	}
	for _, t := range DefaultRedTools {
		l.Red.Tools[t] = true
	}
	for _, t := range DefaultYellowTools {
		l.Yellow.Tools[t] = true
	}
	return l
}

// privilege are the programs that raise privilege.
var privilege = []string{"sudo", "su", "doas", "pkexec"}

// red reports whether the program name is red: one that raises privilege, which
// is red on every node, or one the red set names.
func (g *Gate) red(name string) bool {
	return slices.Contains(privilege, name) || g.Levels.Red.command(name)
}

// tool reports whether the set names tool.
func (s Set) tool(name string) bool { return matches(s.Tools, name) }

// command reports whether the set names the program name.
func (s Set) command(name string) bool { return matches(s.Commands, name) }

func matches(set map[string]bool, name string) bool {
	if set[name] {
		return true
	}
	for p := range set {
		if ok, _ := path.Match(p, name); ok {
			return true
		}
	}
	return false
}

// Runs reports whether an agent in mode m runs an action of level l with no
// question, when nothing before the mode decided it (ADR-0105 point 2): auto
// runs green, skip green and yellow, and no mode red.
func Runs(m core.Mode, l Level) bool {
	switch m {
	case core.ModeAuto:
		return l == Green
	case core.ModeSkip:
		return l <= Yellow
	}
	return false
}

// upstream reports whether tool is pao's call of an upstream server's tool,
// named "pao.<upstream>__<tool>": one the gate cannot enumerate ahead of time.
func upstream(tool string) bool {
	return strings.HasPrefix(tool, "pao.") && strings.Contains(tool, "__")
}

// level is the action's danger level, and for red why (ADR-0105). act is the
// action as pao read it.
func (g *Gate) level(req Request, act action.Action) (Level, string) {
	switch req.Tool {
	case action.ShellTool:
		if why := g.redLine(act); why != "" {
			return Red, why
		}
		if g.yellowIn(act.Commands) {
			return Yellow, ""
		}
		return Green, ""
	case action.ExecAction:
		ex, err := action.OfExec(req.Tool, req.Input)
		if err != nil || ex.Target == nil {
			return Green, ""
		}
		where := ex.Target.String()
		for _, c := range ex.Commands {
			if why := g.redCommand(c); why != "" {
				return Red, why + " on " + where
			}
		}
		if g.yellowIn(ex.Commands) {
			return Yellow, ""
		}
		return Green, ""
	}
	if g.Levels.Red.tool(req.Tool) {
		return Red, req.Tool + " is in the red set"
	}
	// pao's own file tools reach what pao reaches, outside the agent's
	// confinement: on a file the agent does not own they are red.
	if _, file := fileTools[req.Tool]; file && strings.HasPrefix(req.Tool, "pao.") && !g.ownedFile(req) {
		return Red, req.Tool + " names a file the agent does not own"
	}
	if g.Levels.Yellow.tool(req.Tool) {
		return Yellow, ""
	}
	// An upstream tool is yellow unless the node reads it as a read
	// (ADR-0105 point 6).
	if upstream(req.Tool) && !g.Policy.Reads(req.Tool, act.Input) {
		return Yellow, ""
	}
	return Green, ""
}

// yellowIn reports whether any of cmds runs a program the yellow set names.
func (g *Gate) yellowIn(cmds []action.Command) bool {
	for _, c := range cmds {
		if g.Levels.Yellow.command(filepath.Base(c.Binary)) {
			return true
		}
		for _, w := range c.Via {
			if g.Levels.Yellow.command(filepath.Base(w.Name)) {
				return true
			}
		}
	}
	return false
}

// redCommand says why c is red, or "" when it is not: it raises privilege, or
// runs a program the red set names, itself or under a wrapper, or removes
// recursively and by force.
func (g *Gate) redCommand(c action.Command) string {
	if c.Sudo || c.SudoUser != "" {
		return "it raises privilege"
	}
	if b := filepath.Base(c.Binary); g.red(b) {
		return "it runs " + b
	}
	for _, w := range c.Via {
		if b := filepath.Base(w.Name); g.red(b) {
			return "it runs " + b
		}
	}
	if forcedRecursive(c) {
		return "it removes recursively and by force"
	}
	return ""
}

// forcedRecursive reports whether c is rm with -r and -f among its options.
func forcedRecursive(c action.Command) bool {
	if filepath.Base(c.Binary) != "rm" {
		return false
	}
	var r, f bool
	for _, a := range c.Args {
		switch {
		case a == "--":
			return r && f
		case a == "--recursive":
			r = true
		case a == "--force":
			f = true
		case strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--"):
			r = r || strings.ContainsAny(a, "rR")
			f = f || strings.ContainsRune(a, 'f')
		}
	}
	return r && f
}

// redLine says why a shell line is red, or "" when it is not. A resolved
// command is red as redCommand says, on this node or another host. A line pao
// could not resolve is not raised for being unresolved; its words are only
// checked for the red set's programs, those before its first ssh as run here
// and those after it as sent to another host (ADR-0105 point 5, ADR-0104
// points 3, 4 and 7).
func (g *Gate) redLine(act action.Action) string {
	for _, c := range act.Commands {
		why := g.redCommand(c)
		if why == "" {
			continue
		}
		if local(c) {
			return why + " on this node"
		}
		where := c.Host
		if c.User != "" {
			where = c.User + "@" + c.Host
		}
		return why + " on " + where
	}
	if act.Refused == nil {
		return ""
	}
	here, there := atSSH(act.Input)
	for _, w := range here {
		if b := filepath.Base(w); g.red(b) {
			return "it may run " + b + " on this node"
		}
	}
	for _, w := range there {
		if b := filepath.Base(w); g.red(b) {
			return "it may run " + b + " on another host"
		}
	}
	return ""
}
