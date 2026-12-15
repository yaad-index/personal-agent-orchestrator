// Package command is pao's own chat commands (ADR-0026): a message whose first
// word is /pao is read here and never reaches an agent. Each command is an
// operation the node already offers its operator surface, run through the same
// checks. Help and dispatch come from one table, so help cannot list a command
// that does not exist or miss one that does.
package command

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// Prefix is the first word of a command.
const Prefix = "/pao"

// Ops is what the commands do: the operator surface's own operations.
type Ops interface {
	// SetStream binds the agent's output to channel at level; an empty channel
	// clears the binding.
	SetStream(ctx context.Context, agent, channel string, level int) error
	// View pauses or resumes the agent's view.
	View(ctx context.Context, agent, action string) error
	// Log pauses or resumes the agent's log channel (ADR-0058 point 7): action
	// is "pause" or "resume".
	Log(ctx context.Context, agent, action string) error
	// Decide answers a gate question: decision is "allow", "always" or "deny".
	// reason is the rest of the answer: a denial's reason, or the scope an
	// "always" remembers (ADR-0091).
	Decide(ctx context.Context, id, decision, reason string) error
	// Choose answers a menu an agent waits on (ADR-0067 point 3): choice is an
	// option's number, "leave" or "stop".
	Choose(ctx context.Context, id, choice string) error
	// Agents lists the agents the operator may reach under the access matrix,
	// as the node's agent list shows them: an agent out of reach is left out, as
	// if it did not exist (ADR-0012 point 4).
	Agents(ctx context.Context) ([]Agent, error)
	// Bind sets a standing binding (ADR-0029 point 8) and returns it as set,
	// its defaults filled in.
	Bind(ctx context.Context, b Binding) (Binding, error)
	// Unbind removes a standing binding set while the node runs.
	Unbind(ctx context.Context, b Binding) (Binding, error)
	// Bindings lists the standing bindings of the agents the operator may
	// reach, of one agent when agent is not empty.
	Bindings(ctx context.Context, agent string) ([]Binding, error)
	// Spawn starts a temporary agent from recipe (ADR-0006 point 2), its stream
	// bound to channel, and returns its name. An empty name is generated from the
	// recipe. On an agent created that did not become ready it returns the name
	// with the error. The agent answers on channel too; with takeOver it may
	// take a channel that has an agent until it ends (ADR-0079). A seed makes
	// its workdir from a harvest: any one's id (ADR-0096), or "latest", the
	// newest of the recipe's lineage; empty starts it fresh (ADR-0089).
	Spawn(ctx context.Context, recipe, name, channel string, takeOver bool, seed string) (string, error)
	// Kill harvests a temporary agent's outputs and then removes it (ADR-0006
	// point 4).
	Kill(ctx context.Context, name string, noCollect bool) (Killed, error)
	// File reads a file from the agent's working directory for the caller
	// (ADR-0052). An agent the caller may not address, and a path that is not
	// a regular file inside the working directory, are both a refusal that
	// says nothing about which.
	File(ctx context.Context, agent, path string) (File, error)
	// Mode reads an agent's permission mode, setting it to mode first where
	// mode is not empty (ADR-0094 point 6).
	Mode(ctx context.Context, agent, mode string) (AgentMode, error)
	// BrowserLink is a fresh link to the agent's browser view (ADR-0101): who
	// holds it sees and drives that browser until it expires. An agent the
	// caller may not address, and one with no browser to show, are both a
	// refusal that says nothing about which.
	BrowserLink(ctx context.Context, agent string) (BrowserLink, error)
}

// AgentMode is an agent's permission mode as /pao mode shows it.
type AgentMode struct {
	// Set is the agent's own mode; empty for none, which is ask.
	Set string
	// Mode is the mode in effect.
	Mode string
	// From are the tags the mode in effect is taken from where it is not the
	// agent's own.
	From []string
	// Unconfined is set where the mode in effect is auto or skip but the agent's
	// session was not started confined, so it is asked as in ask mode.
	Unconfined bool
}

// File is a file a command sends to its caller alone.
type File struct {
	Name string
	Data []byte
}

// BrowserLink is a link to an agent's browser view, and when it stops working.
type BrowserLink struct {
	URL     string
	Expires time.Time
}

// Killed is what a kill reports.
type Killed struct {
	// Harvest is the id of what was harvested.
	Harvest string
	// Report is what was harvested, file by file, where the node has it; empty
	// for a kill on another node of the mesh.
	Report string
	// WorkdirKept is whether the workdir was kept.
	WorkdirKept bool
	// NotCollected is an end without a harvest, as asked (ADR-0092).
	NotCollected bool
}

// Binding is one standing binding as the commands show it: a destination, by
// name, following one of an agent's streams.
type Binding struct {
	Agent string
	// Stream is "stdout" or "stderr"; empty is stdout.
	Stream string
	To     string
	// Level is a number or "log"; empty is the node's.
	Level  string
	Prefix string
	// From is where the binding was set: "config" or "runtime".
	From string
}

// Agent is one agent as /pao agents lists it.
type Agent struct {
	Name string
	Tags []string
	// State is "running" or "stopped".
	State string
	// Mode is the agent's permission mode where it is not the default ask
	// (ADR-0094 point 6); empty for ask, and for an agent another node judges.
	Mode string
}

// Caller is who sent a command, and where from.
type Caller struct {
	// Channel is the channel the command came in on. A command's answer goes
	// back there, to the caller alone (ADR-0026 point 5).
	Channel string
	// Operator is whether the caller's subject is routed as the operator.
	Operator bool
	// Later sends the caller alone a later answer, for a command whose outcome
	// comes after its reply, such as a spawn. Nil where no later answer can be
	// sent: such a command is then not available.
	Later func(ctx context.Context, text string)
}

// Result is what a command came to. A command that addresses an agent or a tag
// sets Address and Text: the caller routes Text to Address. Any other command sets
// Reply, the text to send the caller.
type Result struct {
	Reply   string
	Address *core.Target
	Text    string
	// File, when set, is sent to the caller alone with Reply (ADR-0052 point
	// 1). A channel that can't carry files answers that instead.
	File *File
	// Private sends Reply to the caller alone, in their private conversation
	// with pao, also when the command came from a group (ADR-0101): a group is
	// told at most that it could not be sent, never the reply.
	Private bool
}

// spec is one command of the table.
type spec struct {
	word  string
	args  string
	about string
	// operator marks a command only the operator may run (ADR-0026 point 3).
	operator bool
	run      func(ctx context.Context, ops Ops, c Caller, args []string, rest string) (Result, bool)
}

// table is every command, in the order help lists them.
var table = []spec{
	{word: "help", about: "show the commands you may run"}, // run by Run itself: help reads the table
	{word: "agent", args: "<name> <message>", about: "send a message to an agent (short form: /pao <name> <message>)", run: runAgent},
	{word: "tag", args: "<tag> <message>", about: "send a message to every agent with a tag", run: runTag},
	{word: "agents", about: "list the agents you may reach, with their tags and whether each is running", operator: true, run: runAgents},
	{word: "stream", args: "<agent> [channel] [level] | <agent> --clear", about: "send an agent's output to one channel (this one if none is named), at a level; --clear sends it to every channel again", operator: true, run: runStream},
	{word: "bind", args: "<agent> <destination> [stderr] [level|log] [prefix]", about: "make a destination (group:<name>, private:<subject>, channel:local) follow an agent's output, or with stderr its gate questions and notices", operator: true, run: runBind},
	{word: "unbind", args: "<agent> <destination> [stderr]", about: "remove a binding set with bind", operator: true, run: runUnbind},
	{word: "bindings", args: "[agent]", about: "list the standing bindings, and where each was set", operator: true, run: runBindings},
	{word: "spawn", args: "<recipe> [name] [--take-over] [--seed <harvest|latest>]", about: "start a temporary agent from a recipe that answers on this channel; --take-over takes the channel from its agent until the new one ends; --seed makes its working directory from a harvest of the recipe's, or its latest; you are told when it is ready", operator: true, run: runSpawn},
	{word: "kill", args: "<agent> [--no-collect]", about: "harvest a temporary agent's outputs, then remove it; --no-collect removes it with nothing kept", operator: true, run: runKill},
	{word: "mode", args: "<agent> [ask|auto|skip|plan]", about: "show an agent's permission mode, or set it: ask puts what nothing else allows to you, auto lets it through but for the node's deny-list, skip lets it all through, plan lets only reads run; it applies from the agent's next action", operator: true, run: runMode},
	{word: "file", args: "<agent> <path>", about: "send you a file from an agent's working directory", run: runFile},
	{word: "browser", args: "<agent>", about: "send you, privately, a fresh link to an agent's browser view: whoever has it sees and drives that browser until it expires", operator: true, run: runBrowser},
	{word: "view", args: "<agent> pause|resume", about: "hold an agent's output back, or send what was held and let it through again", operator: true, run: runView},
	{word: "log", args: "<agent> pause|resume", about: "stop sending an agent's output to its log channel, or start again; what it says meanwhile is not sent later", operator: true, run: runLog},
	{word: "allow", args: "<question>", about: "allow what a gate question asks, once", operator: true, run: decide("allow")},
	{word: "always", args: "<question> [any]", about: "allow what a gate question asks, and remember it: exactly this, or with any for a command with any arguments", operator: true, run: decide("always")},
	{word: "deny", args: "<question> [reason]", about: "deny what a gate question asks", operator: true, run: decide("deny")},
	{word: "choose", args: "<question> <option>|leave|stop", about: "answer a menu an agent waits on: send the keys of an option by its number, send nothing, or stop the agent", operator: true, run: runChoose},
}

// Words returns the command words, in table order.
func Words() []string {
	out := make([]string, len(table))
	for i, s := range table {
		out[i] = s.word
	}
	return out
}

// Is reports whether text is a command: its first word is /pao, alone or with the
// bot's own name after an "@", as a chat client writes it in a group.
func Is(text string) bool {
	head, _, _ := strings.Cut(strings.TrimSpace(text), " ")
	head, _, _ = strings.Cut(head, "\n")
	return head == Prefix || strings.HasPrefix(head, Prefix+"@")
}

func lookup(word string) (spec, bool) {
	for _, s := range table {
		if s.word == word {
			return s, true
		}
	}
	return spec{}, false
}

// Run reads and runs one command. It never fails: what goes wrong is the reply. A
// command the caller may not run is answered as one that does not exist, so the
// answer does not reveal what exists (ADR-0026 point 3).
func Run(ctx context.Context, ops Ops, c Caller, text string) Result {
	text = strings.TrimSpace(text)
	_, rest, _ := strings.Cut(text, " ")
	word, rest := cut(rest)
	if word == "" {
		return Result{Reply: Help(c)}
	}
	s, ok := lookup(word)
	if !ok {
		// The short form: /pao <name> <message>.
		if strings.TrimSpace(rest) == "" {
			return Result{Reply: fmt.Sprintf("unknown command %q.\n%s", word, Help(c))}
		}
		return address(core.ByName, word, rest)
	}
	if s.operator && !c.Operator {
		return Result{Reply: fmt.Sprintf("unknown command %q.\n%s", word, Help(c))}
	}
	args := strings.Fields(rest)
	if s.run == nil {
		if len(args) > 0 {
			return Result{Reply: "usage: " + usage(s)}
		}
		return Result{Reply: Help(c)}
	}
	res, ok := s.run(ctx, ops, c, args, rest)
	if !ok {
		return Result{Reply: "usage: " + usage(s)}
	}
	return res
}

// cut splits off the first word of s; the rest keeps its own spacing and lines.
func cut(s string) (word, rest string) {
	s = strings.TrimLeft(s, " \t\n")
	i := strings.IndexAny(s, " \t\n")
	if i < 0 {
		return s, ""
	}
	return s[:i], strings.TrimLeft(s[i:], " \t")
}

func usage(s spec) string {
	u := Prefix + " " + s.word
	if s.args != "" {
		u += " " + s.args
	}
	return u
}

// Help lists the commands the caller may run (ADR-0026 point 6).
func Help(c Caller) string {
	var b strings.Builder
	b.WriteString("pao commands:")
	for _, s := range table {
		if s.operator && !c.Operator {
			continue
		}
		fmt.Fprintf(&b, "\n%s: %s", usage(s), s.about)
	}
	return b.String()
}

func address(kind core.TargetKind, value, rest string) Result {
	return Result{Address: &core.Target{Kind: kind, Value: value}, Text: strings.TrimSpace(rest)}
}

func runAgent(_ context.Context, _ Ops, _ Caller, _ []string, rest string) (Result, bool) {
	return addressed(core.ByName, rest)
}

func runTag(_ context.Context, _ Ops, _ Caller, _ []string, rest string) (Result, bool) {
	return addressed(core.ByTag, rest)
}

func addressed(kind core.TargetKind, rest string) (Result, bool) {
	value, msg := cut(rest)
	if value == "" || strings.TrimSpace(msg) == "" {
		return Result{}, false
	}
	return address(kind, value, msg), true
}

func runAgents(ctx context.Context, ops Ops, _ Caller, args []string, _ string) (Result, bool) {
	if len(args) > 0 {
		return Result{}, false
	}
	agents, err := ops.Agents(ctx)
	if err != nil {
		return Result{Reply: err.Error()}, true
	}
	if len(agents) == 0 {
		return Result{Reply: "no agents you may reach"}, true
	}
	agents = slices.Clone(agents)
	slices.SortFunc(agents, func(a, b Agent) int { return strings.Compare(a.Name, b.Name) })
	var b strings.Builder
	b.WriteString("agents you may reach:")
	for _, a := range agents {
		fmt.Fprintf(&b, "\n%s: %s", a.Name, a.State)
		if a.Mode != "" {
			fmt.Fprintf(&b, "; %s mode", a.Mode)
		}
		if len(a.Tags) > 0 {
			fmt.Fprintf(&b, "; tags %s", strings.Join(a.Tags, ", "))
		}
	}
	return Result{Reply: b.String()}, true
}

func runStream(ctx context.Context, ops Ops, c Caller, args []string, _ string) (Result, bool) {
	if len(args) == 0 || len(args) > 3 {
		return Result{}, false
	}
	agent := args[0]
	if len(args) == 2 && args[1] == "--clear" {
		if err := ops.SetStream(ctx, agent, "", 0); err != nil {
			return Result{Reply: err.Error()}, true
		}
		return Result{Reply: fmt.Sprintf("%s's output goes to every channel again", agent)}, true
	}
	channel, level := c.Channel, 0
	switch len(args) {
	case 2:
		// One argument after the agent: a level if it is a number, else a channel.
		if n, err := strconv.Atoi(args[1]); err == nil {
			level = n
		} else {
			channel = args[1]
		}
	case 3:
		n, err := strconv.Atoi(args[2])
		if err != nil {
			return Result{}, false
		}
		channel, level = args[1], n
	}
	if strings.HasPrefix(channel, "-") {
		return Result{}, false
	}
	if err := ops.SetStream(ctx, agent, channel, level); err != nil {
		return Result{Reply: err.Error()}, true
	}
	at := "the node's level"
	if level > 0 {
		at = "level " + strconv.Itoa(level)
	}
	return Result{Reply: fmt.Sprintf("%s's output goes to %s only, at %s", agent, channel, at)}, true
}

func runView(ctx context.Context, ops Ops, _ Caller, args []string, _ string) (Result, bool) {
	if len(args) != 2 || (args[1] != "pause" && args[1] != "resume") {
		return Result{}, false
	}
	if err := ops.View(ctx, args[0], args[1]); err != nil {
		return Result{Reply: err.Error()}, true
	}
	if args[1] == "pause" {
		return Result{Reply: fmt.Sprintf("%s's view is paused", args[0])}, true
	}
	return Result{Reply: fmt.Sprintf("%s's view is resumed", args[0])}, true
}

func runBrowser(ctx context.Context, ops Ops, _ Caller, args []string, _ string) (Result, bool) {
	if len(args) != 1 {
		return Result{}, false
	}
	l, err := ops.BrowserLink(ctx, args[0])
	if err != nil {
		return Result{Reply: err.Error()}, true
	}
	mins := max(1, int(time.Until(l.Expires).Round(time.Minute)/time.Minute))
	return Result{Reply: fmt.Sprintf("%s's browser, for the next %d minutes (until %s UTC); ask again for a new link:\n%s",
		args[0], mins, l.Expires.UTC().Format("15:04"), l.URL), Private: true}, true
}

func runLog(ctx context.Context, ops Ops, _ Caller, args []string, _ string) (Result, bool) {
	if len(args) != 2 || (args[1] != "pause" && args[1] != "resume") {
		return Result{}, false
	}
	if err := ops.Log(ctx, args[0], args[1]); err != nil {
		return Result{Reply: err.Error()}, true
	}
	if args[1] == "pause" {
		return Result{Reply: fmt.Sprintf("%s's log channel is paused", args[0])}, true
	}
	return Result{Reply: fmt.Sprintf("%s's log channel is resumed", args[0])}, true
}

func runChoose(ctx context.Context, ops Ops, _ Caller, args []string, _ string) (Result, bool) {
	if len(args) != 2 {
		return Result{}, false
	}
	if err := ops.Choose(ctx, args[0], args[1]); err != nil {
		return Result{Reply: err.Error()}, true
	}
	return Result{Reply: fmt.Sprintf("%s: %s", args[0], args[1])}, true
}

func decide(decision string) func(context.Context, Ops, Caller, []string, string) (Result, bool) {
	return func(ctx context.Context, ops Ops, _ Caller, args []string, rest string) (Result, bool) {
		switch {
		case len(args) == 0:
			return Result{}, false
		case decision == "allow" && len(args) != 1, decision == "always" && len(args) > 2:
			return Result{}, false
		}
		_, reason := cut(rest)
		if err := ops.Decide(ctx, args[0], decision, strings.TrimSpace(reason)); err != nil {
			return Result{Reply: err.Error()}, true
		}
		return Result{Reply: fmt.Sprintf("%s: %s", args[0], decision)}, true
	}
}

// spawnTimeout bounds a spawn run after its command was answered: provisioning
// the workdir and waiting for the agent to be ready. laterTimeout bounds sending
// its outcome, on a context of its own, so a spawn that ran out its time is still
// told. Variables for the tests.
var (
	spawnTimeout = 15 * time.Minute
	laterTimeout = 30 * time.Second
)

// runSpawn reads /pao spawn <recipe> [name] [--take-over] [--seed <harvest|latest>],
// the flags in either order after the names. A spawn provisions a workdir and
// waits for the agent to become ready, which can take minutes, and a channel
// handles its messages one at a time. So the command is answered at once, the
// spawn runs in the background, and its outcome is sent to the caller later.
func runSpawn(ctx context.Context, ops Ops, c Caller, args []string, _ string) (Result, bool) {
	takeOver, seed := false, ""
	var names []string
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--take-over" && !takeOver:
			takeOver = true
		case a == "--seed" && seed == "" && i+1 < len(args) && !strings.HasPrefix(args[i+1], "--"):
			seed = args[i+1]
			i++
		case strings.HasPrefix(a, "--") || takeOver || seed != "":
			// a flag pao doesn't know, or a name after a flag
			return Result{}, false
		default:
			names = append(names, a)
		}
	}
	args = names
	if len(args) < 1 || len(args) > 2 {
		return Result{}, false
	}
	if c.Later == nil {
		return Result{Reply: "spawn is not available on this channel"}, true
	}
	recipe, name := args[0], ""
	if len(args) == 2 {
		name = args[1]
	}
	detached := context.WithoutCancel(ctx)
	bg, cancel := context.WithTimeout(detached, spawnTimeout)
	go func() {
		got, err := ops.Spawn(bg, recipe, name, c.Channel, takeOver, seed)
		cancel()
		tell, done := context.WithTimeout(detached, laterTimeout)
		defer done()
		c.Later(tell, spawned(recipe, got, err))
	}()
	return Result{Reply: fmt.Sprintf("spawning an agent from recipe %s; you will be told when it is ready", recipe)}, true
}

// spawned is the later answer to a spawn.
func spawned(recipe, name string, err error) string {
	switch {
	case err == nil:
		return fmt.Sprintf("%s is ready, spawned from recipe %s", name, recipe)
	case name != "":
		return fmt.Sprintf("%s was created from recipe %s but is not ready: %v\nkill it with /pao kill %s", name, recipe, err, name)
	default:
		return fmt.Sprintf("spawn from recipe %s failed: %v", recipe, err)
	}
}

// noCollect is the word that ends an agent without harvesting it (ADR-0092).
const noCollect = "--no-collect"

func runKill(ctx context.Context, ops Ops, _ Caller, args []string, _ string) (Result, bool) {
	if len(args) < 1 || len(args) > 2 || (len(args) == 2 && args[1] != noCollect) {
		return Result{}, false
	}
	k, err := ops.Kill(ctx, args[0], len(args) == 2)
	if err != nil {
		return Result{Reply: err.Error()}, true
	}
	if k.NotCollected {
		reply := args[0] + " is ended without collecting; nothing it made was kept"
		if k.WorkdirKept {
			reply += "\nthe workdir could not be removed, so it was kept"
		}
		return Result{Reply: reply}, true
	}
	reply := fmt.Sprintf("%s is killed; its outputs are harvested as %s", args[0], k.Harvest)
	if k.Report != "" {
		reply += "\n" + k.Report
	}
	if k.WorkdirKept {
		reply += "\nthe workdir was kept"
	}
	return Result{Reply: reply}, true
}

func runMode(ctx context.Context, ops Ops, _ Caller, args []string, _ string) (Result, bool) {
	if len(args) < 1 || len(args) > 2 {
		return Result{}, false
	}
	set := ""
	if len(args) == 2 {
		set = args[1]
	}
	m, err := ops.Mode(ctx, args[0], set)
	if err != nil {
		return Result{Reply: err.Error()}, true
	}
	return Result{Reply: ModeReply(args[0], m, set != "")}, true
}

// ModeReply says an agent's mode, and where the mode in effect is not the one
// set on it, which tags it is taken from; changed says it was just set.
func ModeReply(agent string, m AgentMode, changed bool) string {
	var b strings.Builder
	switch {
	case changed:
		fmt.Fprintf(&b, "%s is set to %s mode, from its next action", agent, m.Set)
	case m.Set == "":
		fmt.Fprintf(&b, "%s has no mode of its own", agent)
	default:
		fmt.Fprintf(&b, "%s is set to %s mode", agent, m.Set)
	}
	switch {
	case len(m.From) > 0:
		fmt.Fprintf(&b, "; in effect it is %s, from %s %s", m.Mode, plural(len(m.From), "tag", "tags"), strings.Join(m.From, ", "))
	case m.Set == "":
		b.WriteString(", so it asks")
	}
	if m.Unconfined {
		b.WriteString("; its session was not started confined, so it is asked as in ask mode until it is")
	}
	return b.String()
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// Streams a binding follows.
const (
	streamStdout = "stdout"
	streamStderr = "stderr"
)

// runFile reads /pao file <agent> <path>. The path is the rest of the line,
// so it may hold a space.
func runFile(ctx context.Context, ops Ops, _ Caller, args []string, rest string) (Result, bool) {
	if len(args) < 2 {
		return Result{}, false
	}
	agent := args[0]
	_, path := cut(rest)
	path = strings.TrimSpace(path)
	f, err := ops.File(ctx, agent, path)
	if err != nil {
		return Result{Reply: err.Error()}, true
	}
	return Result{Reply: fmt.Sprintf("%s from %s", path, agent), File: &f}, true
}

// runBind reads /pao bind <agent> <destination> [stdout|stderr] [level|log]
// [prefix]. The prefix is the rest of the line, so it may hold a space.
func runBind(ctx context.Context, ops Ops, _ Caller, args []string, rest string) (Result, bool) {
	if len(args) < 2 {
		return Result{}, false
	}
	b := Binding{Agent: args[0], To: args[1]}
	_, rest = cut(rest)
	_, rest = cut(rest)
	if w, more := cut(rest); w == streamStdout || w == streamStderr {
		b.Stream, rest = w, more
	}
	if w, more := cut(rest); w == "log" || isNumber(w) {
		b.Level, rest = w, more
	}
	b.Prefix = strings.TrimSpace(rest)
	set, err := ops.Bind(ctx, b)
	if err != nil {
		return Result{Reply: err.Error()}, true
	}
	return Result{Reply: describeBinding(set, "follows")}, true
}

func runUnbind(ctx context.Context, ops Ops, _ Caller, args []string, _ string) (Result, bool) {
	if len(args) < 2 || len(args) > 3 {
		return Result{}, false
	}
	b := Binding{Agent: args[0], To: args[1]}
	if len(args) == 3 {
		if args[2] != streamStdout && args[2] != streamStderr {
			return Result{}, false
		}
		b.Stream = args[2]
	}
	gone, err := ops.Unbind(ctx, b)
	if err != nil {
		return Result{Reply: err.Error()}, true
	}
	return Result{Reply: fmt.Sprintf("%s no longer follows %s's %s", gone.To, gone.Agent, streamOf(gone))}, true
}

func runBindings(ctx context.Context, ops Ops, _ Caller, args []string, _ string) (Result, bool) {
	if len(args) > 1 {
		return Result{}, false
	}
	agent := ""
	if len(args) == 1 {
		agent = args[0]
	}
	bs, err := ops.Bindings(ctx, agent)
	if err != nil {
		return Result{Reply: err.Error()}, true
	}
	if len(bs) == 0 {
		return Result{Reply: "no standing bindings"}, true
	}
	var out strings.Builder
	out.WriteString("standing bindings:")
	for _, b := range bs {
		fmt.Fprintf(&out, "\n%s (%s)", describeBinding(b, "follows"), b.From)
	}
	return Result{Reply: out.String()}, true
}

// describeBinding says a binding in one line, by destination name.
func describeBinding(b Binding, verb string) string {
	s := fmt.Sprintf("%s %s %s's %s", b.To, verb, b.Agent, streamOf(b))
	if b.Level != "" {
		s += " at level " + b.Level
	}
	if b.Prefix != "" {
		s += fmt.Sprintf(", prefix %q", b.Prefix)
	}
	return s
}

func streamOf(b Binding) string {
	if b.Stream == "" {
		return streamStdout
	}
	return b.Stream
}

func isNumber(s string) bool {
	_, err := strconv.Atoi(s)
	return err == nil
}

// notProposable are the command words a governor may not propose (ADR-0030):
// help answers nothing to run, and a gate question is answered by the operator
// alone.
var notProposable = map[string]bool{"help": true, "allow": true, "always": true, "deny": true, "choose": true}

// Proposal is one command a governor may propose, as its instructions list it.
type Proposal struct {
	Usage string
	About string
}

// Proposals lists the commands a governor may propose, in the table's order:
// every one, or those of only when it is not empty.
func Proposals(only []string) []Proposal {
	var out []Proposal
	for _, s := range table {
		if !ProposableWord(s.word) || (len(only) > 0 && !slices.Contains(only, s.word)) {
			continue
		}
		out = append(out, Proposal{Usage: usage(s), About: s.about})
	}
	return out
}

// ProposableWord reports whether a governor may propose the command word w.
func ProposableWord(w string) bool {
	_, ok := lookup(w)
	return ok && !notProposable[w]
}

// Proposable checks that text is exactly one command a governor may propose
// (ADR-0030 point 3) and returns it trimmed, as it is shown and run: one line,
// beginning "/pao " and a command word of the table other than help and the gate's
// answers. The short form "/pao <name> <message>" is not proposed; the long form
// "/pao agent <name> <message>" says the same and cannot be read as a command.
// When only is not empty, the word must also be one of only: the node's narrower
// set.
func Proposable(text string, only []string) (string, error) {
	text = strings.TrimSpace(text)
	if strings.ContainsAny(text, "\r\n") {
		return "", fmt.Errorf("a proposal is one line")
	}
	head, rest := cut(text)
	if head != Prefix {
		return "", fmt.Errorf("a proposal begins %q", Prefix+" ")
	}
	word, _ := cut(rest)
	if !ProposableWord(word) || (len(only) > 0 && !slices.Contains(only, word)) {
		return "", fmt.Errorf("%q is not a command a governor may propose", word)
	}
	return text, nil
}
