package gate

import (
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"slices"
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
	// Description says in plain words what allowing what the group names
	// does. The question for a yellow or red action shows it above the action
	// (ADR-0114 point 5).
	Description string
	// Tools are tools, each by name or by a pattern on the name.
	Tools []string
	// Matches are tools named only for calls whose input a pattern matches
	// (ADR-0114 point 6).
	Matches []Match
	// Commands are programs a shell command runs, each by name or by a
	// pattern on the name ("mkfs.*").
	Commands []string
	// Flagged are programs the group names only when they run with certain
	// options.
	Flagged []Flagged

	// shipped marks a group as pao's own, as ShippedGroups gives it; a
	// configured group, even one that replaces a shipped group by name,
	// never carries it.
	shipped bool
}

// Match is a tool, by name, and a regular expression over a call's canonical
// input (its arguments as JSON with sorted keys): it names the calls of the
// tool whose input the expression matches.
type Match struct {
	Tool  string
	Input string

	re *regexp.Regexp
}

// NewMatch reads a match, refusing an expression that does not compile.
func NewMatch(tool, input string) (Match, error) {
	if tool == "" {
		return Match{}, fmt.Errorf("a match names no tool")
	}
	re, err := regexp.Compile(input)
	if err != nil {
		return Match{}, fmt.Errorf("match for %q: %w", tool, err)
	}
	return Match{Tool: tool, Input: input, re: re}, nil
}

func (m Match) matches(tool, input string) bool {
	if m.Tool != tool {
		return false
	}
	if m.re == nil {
		re, err := regexp.Compile(m.Input)
		if err != nil {
			// a match that does not compile names every call of its tool:
			// it fails toward the higher level, never past it
			return true
		}
		m.re = re
	}
	return m.re.MatchString(input)
}

// names reports whether the group names a call of tool with this input, by
// the tool's name or by a match on its input. A node-admin read passes over
// the shipped node-admin group's own "pao.node_admin.*" pattern and only that:
// a configured group, even one that replaces the shipped group by its name,
// any other pattern, a tool named in full, or a match on its input still
// names it.
func (gr Group) names(tool, input string, nodeAdminRead bool) bool {
	for _, p := range gr.Tools {
		if nodeAdminRead && gr.shipped && gr.Name == NodeAdminGroup && p == NodeAdminActions {
			continue
		}
		if anyMatch([]string{p}, tool) {
			return true
		}
	}
	for _, m := range gr.Matches {
		if m.matches(tool, input) {
			return true
		}
	}
	return false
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

// The patterns naming the acts that manage the node itself (ADR-0137): every
// node-admin act is "pao.node_admin.<kind>" and every node-root act
// "pao.node_root.<kind>".
const (
	NodeAdminActions = "pao.node_admin.*"
	NodeRootActions  = "pao.node_root.*"
)

// NodeAdminGroup is the name of the group naming the node-admin acts that
// change something.
const NodeAdminGroup = "node-admin"

// ShippedGroups are pao's own groups, loaded on every node by name, each of
// which the node's configuration may replace, move or empty (ADR-0106 points
// 3 and 6).
func ShippedGroups() []Group {
	groups := []Group{
		{Name: "disk-destructive", Level: Red,
			Description: "Can erase a disk or a filesystem, or delete a whole tree of files, past undoing.",
			Commands:    []string{"mkfs", "mkfs.*", "wipefs", "fdisk", "sfdisk", "parted", "dd"},
			Flagged:     []Flagged{{Command: "rm", Flags: [][]string{{"-r", "-R", "--recursive"}, {"-f", "--force"}}}}},
		{Name: "power", Level: Red,
			Description: "Shuts the machine down or restarts it: everything running on it stops.",
			Commands:    []string{"shutdown", "reboot", "poweroff", "halt"}},
		{Name: "privilege", Level: Red,
			Description: "Runs as another user, usually root: past the agent's own reach on that machine.",
			Commands:    []string{"sudo", "su", "doas", "pkexec"}},
		{Name: "control-plane", Level: Red,
			Description: "Starts or stops agents, or sets work and triggers that run as the operator.",
			Tools: []string{"pao.spawn", "pao.kill", "pao.create_operator_task", "pao.promote_operator_task", "pao.set_operator_trigger", "pao.fire_trigger",
				"pao.node_admin.set_operator_trigger", "pao.node_admin.fire_trigger", "pao.node_admin.accept_node_triggers",
				"pao.node_admin.operate_create_task", "pao.node_admin.operate_edit_task", "pao.node_admin.operate_accept_task", "pao.node_admin.operate_release_task", "pao.node_admin.operate_cancel_task", "pao.node_admin.operate_reject_task", "pao.node_admin.operate_retry_task", "pao.node_admin.operate_resume_task", "pao.node_admin.operate_promote_task", "pao.node_admin.operate_dismiss_task", "pao.node_admin.operate_comment_task", "pao.node_admin.operate_spawn", "pao.node_admin.operate_kill", "pao.node_admin.operate_start",
				"pao.node_admin.operate_stop", "pao.node_admin.operate_resume", "pao.node_admin.operate_restart", "pao.node_admin.operate_message", "pao.node_admin.operate_delete_harvest"}},
		// Managing the node itself (ADR-0137 point 3): the node-root acts,
		// which reach its keys and the gate's own rules, at the highest
		// level, and its configuration, restart and update at a level that
		// asks under the default mode. Each act is its own action under its
		// prefix, so an answer for one never covers another.
		{Name: "node-root", Level: Red,
			Description: "Changes the node's keys: its secret entries, access grants, the gate's own rules or remembered allows, or who is an operator and how pao reaches them.",
			Tools:       []string{NodeRootActions}},
		// The pattern names the node-admin acts that change something; a
		// node-admin act the policy reads as a read (read_tag, and the tag
		// list it gives) is passed over by this group's pattern and stays
		// green, so it runs unasked as any read does (ADR-0090; see
		// toolLevel).
		{Name: NodeAdminGroup, Level: Yellow,
			Description: "Changes the node's configuration (its profiles, tags, triggers, channels or accounts), or restarts or updates it.",
			Tools:       []string{NodeAdminActions}},
		// The tools a node posts publicly with are its own upstream servers',
		// which pao cannot name ahead of time; an upstream tool is yellow
		// anyway unless the node reads it as a read.
		{Name: "public-writes", Level: Yellow,
			Description: "Posts publicly as the operator: others can see it, and it may not be taken back."},
		{Name: "pao-writes", Level: Yellow,
			Description: "Sends a message on, or creates or changes a task, which another agent may then act on.",
			Tools:       []string{"pao.route", "pao.create_task", "pao.promote_task", "pao.edit_task", "pao.cancel_task", "pao.comment_task", "pao.accept_task", "pao.reject_task", "pao.release_task"}},
	}
	for i := range groups {
		groups[i].shipped = true
	}
	return groups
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

// toolLevel is the highest level of a group naming a call of tool with this
// input, by the tool's name or a match on its input, and that group.
//
// A node-admin act the policy reads as a read is not a change to the node, so
// the node-admin group's "pao.node_admin.*" pattern passes over it (that
// pattern names the changes, ADR-0137 point 3). Every other group, a
// configured pattern included, still raises it.
func (g *Gate) toolLevel(tool, input string) (Level, string) {
	read := g.nodeAdminRead(tool, input)
	best, in := Green, ""
	for _, gr := range g.Groups {
		if gr.Level > best && gr.names(tool, input, read) {
			best, in = gr.Level, gr.Name
		}
	}
	return best, in
}

// nodeAdminRead reports whether tool is a node-admin act the policy reads as
// a read.
func (g *Gate) nodeAdminRead(tool, input string) bool {
	return g.Policy != nil && strings.HasPrefix(tool, strings.TrimSuffix(NodeAdminActions, "*")) && g.Policy.Reads(tool, input)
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
	case action.ShellTool, action.ExecAction:
		l, why := g.commandsLevel(req, act)
		// A group may name the tool itself, or its calls by their input
		// (ADR-0114 point 6), as for any other tool.
		if tl, in := g.toolLevel(req.Tool, act.Input); tl > l {
			l, why = tl, req.Tool+" is in "+in
		}
		return l, why
	}
	l, in := g.toolLevel(req.Tool, act.Input)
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

// commandsLevel is the level of the commands a shell line or an exec call
// runs, and why.
func (g *Gate) commandsLevel(req Request, act action.Action) (Level, string) {
	if req.Tool == action.ShellTool {
		if why := g.redUnresolved(act); why != "" {
			return Red, why
		}
		return g.linesLevel(act.Commands, where)
	}
	ex, err := action.OfExec(req.Tool, req.Input)
	if err != nil || ex.Target == nil {
		return Green, ""
	}
	// The exec tool's commands carry no host; the call names it.
	on := "on " + ex.Target.String()
	return g.linesLevel(ex.Commands, func(action.Command) string { return on })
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
	here, there := atSSH(act.Line)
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

// described are the descriptions of every yellow or red group that names the
// action, each once, in the groups' order (ADR-0114 point 5): not only the
// group that set its level, so a line that both raises privilege and
// restarts the machine states both.
func (g *Gate) described(req Request, act action.Action) []string {
	var named []string
	add := func(gr Group) {
		if gr.Level > Green && gr.Description != "" && !slices.Contains(named, gr.Description) {
			named = append(named, gr.Description)
		}
	}
	var cmds []action.Command
	var words []string
	switch req.Tool {
	case action.ShellTool:
		cmds = act.Commands
		if act.Refused != nil {
			here, there := atSSH(act.Line)
			words = append(here, there...)
		}
	case action.ExecAction:
		if ex, err := action.OfExec(req.Tool, req.Input); err == nil {
			cmds = ex.Commands
		}
	}
	read := g.nodeAdminRead(req.Tool, act.Input)
	for _, gr := range g.Groups {
		switch {
		case gr.names(req.Tool, act.Input, read):
			add(gr)
		case gr.namesAny(cmds):
			add(gr)
		case gr.Level == Red && slices.ContainsFunc(words, func(w string) bool { return anyMatch(gr.Commands, filepath.Base(w)) }):
			// a line pao could not resolve is red by the words a red group
			// names (ADR-0105 point 5)
			add(gr)
		}
	}
	return named
}

// namesAny reports whether the group names a program any of cmds runs: the
// program, a wrapper pao followed into it, sudo when it runs under sudo, or a
// flagged program with its options, as commandLevel reads them.
func (gr Group) namesAny(cmds []action.Command) bool {
	for _, c := range cmds {
		bin := filepath.Base(c.Binary)
		if anyMatch(gr.Commands, bin) {
			return true
		}
		for _, w := range c.Via {
			if anyMatch(gr.Commands, filepath.Base(w.Name)) {
				return true
			}
		}
		if (c.Sudo || c.SudoUser != "") && anyMatch(gr.Commands, "sudo") {
			return true
		}
		for _, f := range gr.Flagged {
			if f.matches(bin, c.Args) {
				return true
			}
		}
	}
	return false
}
