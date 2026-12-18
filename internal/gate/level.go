package gate

import (
	"path"
	"path/filepath"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// Level is how dangerous an action is (ADR-0105 point 1): green is no risk,
// yellow some risk, red outright dangerous.
type Level int

const (
	// Green is an action no yellow or red group names.
	Green Level = iota
	// Yellow is an action a yellow group names.
	Yellow
	// Red is an action a red group names.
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

// ParseLevel reads a level by its name.
func ParseLevel(s string) (Level, bool) {
	switch s {
	case "green":
		return Green, true
	case "yellow":
		return Yellow, true
	case "red":
		return Red, true
	}
	return Green, false
}

// Group is a kind of danger by name, and the level of what it names (ADR-0106
// point 1). Several groups may share a level; what no group names is green.
type Group struct {
	Name  string
	Level Level
	// Tools are tools, each by name or by a pattern on the name.
	Tools []string
	// Commands are programs a shell command runs, each by name or by a
	// pattern on the name ("mkfs.*").
	Commands []string
	// Flagged are programs the group names only when they run with certain
	// options.
	Flagged []Flagged
}

// Flagged is a program, by name, with the options it must carry to be named:
// each of Flags is one option in its spellings ("-r", "-R", "--recursive"),
// and every one of them must be among its arguments. A one-letter option may
// be among others ("-rf"); a long one is matched whole. Arguments after "--"
// are not options.
type Flagged struct {
	Command string
	Flags   [][]string
}

// ShippedGroups are pao's own groups, loaded on every node by name, each of
// which the node's configuration may replace, move or empty (ADR-0106 points
// 3 and 6).
func ShippedGroups() []Group {
	return []Group{
		{Name: "disk-destructive", Level: Red,
			Commands: []string{"mkfs", "mkfs.*", "wipefs", "fdisk", "sfdisk", "parted", "dd"},
			Flagged:  []Flagged{{Command: "rm", Flags: [][]string{{"-r", "-R", "--recursive"}, {"-f", "--force"}}}}},
		{Name: "power", Level: Red, Commands: []string{"shutdown", "reboot", "poweroff", "halt"}},
		{Name: "privilege", Level: Red, Commands: []string{"sudo", "su", "doas", "pkexec"}},
		{Name: "control-plane", Level: Red,
			Tools: []string{"pao.spawn", "pao.kill", "pao.create_operator_task", "pao.set_operator_trigger", "pao.fire_trigger"}},
		// The tools a node posts publicly with are its own upstream servers',
		// which pao cannot name ahead of time; an upstream tool is yellow
		// anyway unless the node reads it as a read.
		{Name: "public-writes", Level: Yellow},
		{Name: "pao-writes", Level: Yellow,
			Tools: []string{"pao.route", "pao.create_task", "pao.edit_task", "pao.cancel_task", "pao.comment_task", "pao.accept_task", "pao.release_task"}},
	}
}

// WithGroups is the shipped groups with configured merged onto them: a
// configured group replaces the shipped group of its name, and one of a new
// name is added. A shipped group is removed only by naming it.
func WithGroups(configured []Group) []Group {
	out := ShippedGroups()
	for _, c := range configured {
		replaced := false
		for i := range out {
			if out[i].Name == c.Name {
				out[i], replaced = c, true
			}
		}
		if !replaced {
			out = append(out, c)
		}
	}
	return out
}

// toolLevel is the highest level of a group naming tool, and that group.
func (g *Gate) toolLevel(tool string) (Level, string) {
	best, in := Green, ""
	for _, gr := range g.Groups {
		if gr.Level > best && anyMatch(gr.Tools, tool) {
			best, in = gr.Level, gr.Name
		}
	}
	return best, in
}

// programLevel is the highest level of a group naming the program by its
// name, and that group. It does not see a group's flagged programs, which
// need the arguments.
func (g *Gate) programLevel(name string) (Level, string) {
	best, in := Green, ""
	for _, gr := range g.Groups {
		if gr.Level > best && anyMatch(gr.Commands, name) {
			best, in = gr.Level, gr.Name
		}
	}
	return best, in
}

// commandLevel is the highest level of any program c runs (ADR-0106 point
// 4): the program itself, with its arguments, each wrapper pao followed into
// it, and sudo when it runs under sudo. It says why for a level above green.
func (g *Gate) commandLevel(c action.Command) (Level, string) {
	best, why := Green, ""
	raise := func(l Level, w string) {
		if l > best {
			best, why = l, w
		}
	}
	bin := filepath.Base(c.Binary)
	if l, in := g.programLevel(bin); l > Green {
		raise(l, "it runs "+bin+", in "+in)
	}
	for _, w := range c.Via {
		b := filepath.Base(w.Name)
		if l, in := g.programLevel(b); l > Green {
			raise(l, "it runs "+b+", in "+in)
		}
	}
	if c.Sudo || c.SudoUser != "" {
		if l, in := g.programLevel("sudo"); l > Green {
			raise(l, "it runs under sudo, in "+in)
		}
	}
	for _, gr := range g.Groups {
		if gr.Level <= best {
			continue
		}
		for _, f := range gr.Flagged {
			if f.matches(bin, c.Args) {
				raise(gr.Level, "it runs "+bin+" with "+f.spelled()+", in "+gr.Name)
				break
			}
		}
	}
	return best, why
}

// linesLevel is the highest level of any of cmds, and why, with where the
// command that gives it runs, as at says.
func (g *Gate) linesLevel(cmds []action.Command, at func(action.Command) string) (Level, string) {
	best, why := Green, ""
	for _, c := range cmds {
		l, w := g.commandLevel(c)
		if l <= best {
			continue
		}
		best, why = l, w+" "+at(c)
		if best == Red {
			break
		}
	}
	return best, why
}

// where says where c runs: on this node, or on the host it is sent to.
func where(c action.Command) string {
	if local(c) {
		return "on this node"
	}
	if c.User != "" {
		return "on " + c.User + "@" + c.Host
	}
	return "on " + c.Host
}

func (f Flagged) matches(bin string, args []string) bool {
	if f.Command != bin {
		return false
	}
	have := make([]bool, len(f.Flags))
	for _, a := range args {
		if a == "--" {
			break
		}
		for i, spellings := range f.Flags {
			for _, s := range spellings {
				if flagIs(a, s) {
					have[i] = true
				}
			}
		}
	}
	for _, h := range have {
		if !h {
			return false
		}
	}
	return len(have) > 0
}

// flagIs reports whether the argument a carries the option s: a long option
// whole, a one-letter one among the letters of a short argument.
func flagIs(a, s string) bool {
	if strings.HasPrefix(s, "--") {
		return a == s
	}
	return strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.Contains(a[1:], s[1:])
}

// spelled is the options as the question shows them: the first spelling of
// each, "-r and -f".
func (f Flagged) spelled() string {
	names := make([]string, 0, len(f.Flags))
	for _, s := range f.Flags {
		if len(s) > 0 {
			names = append(names, s[0])
		}
	}
	return strings.Join(names, " and ")
}

func anyMatch(patterns []string, name string) bool {
	for _, p := range patterns {
		if p == name {
			return true
		}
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

// level is the action's danger level, and for red why (ADR-0105, ADR-0106).
// act is the action as pao read it. A command is classified by the same
// groups whether it runs here or on another host.
func (g *Gate) level(req Request, act action.Action) (Level, string) {
	switch req.Tool {
	case action.ShellTool:
		if why := g.redUnresolved(act); why != "" {
			return Red, why
		}
		return g.linesLevel(act.Commands, where)
	case action.ExecAction:
		ex, err := action.OfExec(req.Tool, req.Input)
		if err != nil || ex.Target == nil {
			return Green, ""
		}
		// The exec tool's commands carry no host; the call names it.
		on := "on " + ex.Target.String()
		return g.linesLevel(ex.Commands, func(action.Command) string { return on })
	}
	l, in := g.toolLevel(req.Tool)
	if l == Red {
		return Red, req.Tool + " is in " + in
	}
	// pao's own file tools reach what pao reaches, outside the agent's
	// confinement: on a file the agent does not own they are red, whatever
	// the groups say (ADR-0106 point 7).
	if _, file := fileTools[req.Tool]; file && strings.HasPrefix(req.Tool, "pao.") && !g.ownedFile(req) {
		return Red, req.Tool + " names a file the agent does not own"
	}
	if l == Yellow {
		return Yellow, ""
	}
	// An upstream tool is yellow unless the node reads it as a read
	// (ADR-0105 point 6).
	if upstream(req.Tool) && !g.Policy.Reads(req.Tool, act.Input) {
		return Yellow, ""
	}
	return Green, ""
}

// redUnresolved says why a line pao could not resolve is red, or "" when it
// is not. It is not raised for being unresolved; its words are only checked
// for programs a red group names, those before its first ssh as run here and
// those after it as sent to another host (ADR-0105 point 5, ADR-0106 point
// 4). A flagged program is not caught here: the words are not arguments pao
// parsed. A line pao resolved is not read this way at all.
func (g *Gate) redUnresolved(act action.Action) string {
	if act.Refused == nil {
		return ""
	}
	if l, why := g.linesLevel(act.Commands, where); l == Red {
		return why
	}
	here, there := atSSH(act.Input)
	for _, w := range here {
		if b := filepath.Base(w); g.redProgram(b) {
			return "it may run " + b + " on this node"
		}
	}
	for _, w := range there {
		if b := filepath.Base(w); g.redProgram(b) {
			return "it may run " + b + " on another host"
		}
	}
	return ""
}

func (g *Gate) redProgram(name string) bool {
	l, _ := g.programLevel(name)
	return l == Red
}
