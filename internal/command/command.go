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
	"github.com/yaad-index/personal-agent-orchestrator/internal/reach"
)

// Prefix is the first word of a command.
const Prefix = "/pao"

// Ops is what the commands do: the operator surface's own operations.
type Ops interface {
	// SetStream binds the agent's output to channel at level; an empty channel
	// clears the binding.
	SetStream(ctx context.Context, by By, agent, channel string, level int) error
	// View pauses or resumes the agent's view.
	View(ctx context.Context, by By, agent, action string) error
	// Decide answers a gate question: decision is "allow", "always" or "deny".
	// reason is the rest of the answer: a denial's reason, or the scope an
	// "always" remembers (ADR-0091).
	Decide(ctx context.Context, by By, id, decision, reason string) error
	// Choose answers a menu an agent waits on (ADR-0067 point 3): choice is an
	// option's number, "leave" or "stop".
	Choose(ctx context.Context, by By, id, choice string) error
	// Agents lists the caller’s own agents with visible tags.
	Agents(ctx context.Context, by By) ([]Agent, error)
	// Bind sets a standing binding (ADR-0029 point 8) and returns it as set,
	// its defaults filled in.
	Bind(ctx context.Context, by By, b Binding) (Binding, error)
	// Unbind removes a standing binding set while the node runs.
	Unbind(ctx context.Context, by By, b Binding) (Binding, error)
	// Bindings lists the standing bindings of the agents the caller may
	// reach, of one agent when agent is not empty.
	Bindings(ctx context.Context, by By, agent string) ([]Binding, error)
	// Spawn starts an agent from profile (ADR-0006 point 2), its stream
	// bound to channel, and returns its name. An empty name is generated from the
	// profile. On an agent created that did not become ready it returns the name
	// with the error. The agent answers on channel too; with takeOver it may
	// take a channel that has an agent until it ends (ADR-0079). A seed makes
	// its workdir from a harvest: any one's id (ADR-0096), or "latest", the
	// newest of the profile's lineage; empty starts it fresh (ADR-0089).
	Spawn(ctx context.Context, by By, profile, name, channel string, takeOver bool, seed string, tags ...string) (string, error)
	// Kill harvests an agent's outputs and then removes it (ADR-0006
	// point 4).
	Kill(ctx context.Context, by By, name string, noCollect bool) (Killed, error)
	// File reads a file from the agent's working directory for the caller
	// (ADR-0052). An agent the caller may not address, and a path that is not
	// a regular file inside the working directory, are both a refusal that
	// says nothing about which.
	File(ctx context.Context, by By, agent, path string) (File, error)
	// Mode reads an agent's permission mode, setting it to mode first where
	// mode is not empty (ADR-0094 point 6).
	Mode(ctx context.Context, by By, agent, mode string) (AgentMode, error)
	// BrowserLink is a fresh link to the agent's browser view (ADR-0101): who
	// holds it sees and drives that browser until it expires. An agent the
	// caller may not address, and one with no browser to show, are both a
	// refusal that says nothing about which.
	BrowserLink(ctx context.Context, by By, agent string) (BrowserLink, error)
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
	// Report is what was harvested, file by file.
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
	// (ADR-0094 point 6); empty for ask.
	Mode string
}

// By is who runs an operation: the person, and whether they act as the
// operator (reach.Caller). What they may reach and which channels are theirs
// are decided from it, by the features, not here.
type By = reach.Caller

// Caller is who sent a command, and where from.
type Caller struct {
	// Channel is the channel the command came in on. A command's answer goes
	// back there, to the caller alone (ADR-0026 point 5).
	Channel string
	By
	// PermissionChannel marks the channel where this person receives approvals.
	PermissionChannel bool
	// OwnsAChannel is whether the caller owns any channel. A channel's steering
	// commands are offered to an owner, each refused on a channel the caller
	// does not own (ADR-0128 point 2).
	OwnsAChannel bool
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

// who is who may run a command.
type who int

const (
	// whoAnyone may run it: it reaches only what the caller reaches.
	whoAnyone who = iota
	// whoOwner is a channel's steering: the operator, or a person who owns a
	// channel, and each operation checks the channel it names (ADR-0128
	// point 2).
	whoOwner
	// whoOperator is for menus and administration: the
	// operator's alone (ADR-0046 points 3 to 5).
	whoOperator
)

// spec is one command of the table.
type spec struct {
	word  string
	args  string
	about string
	who   who
	run   func(ctx context.Context, ops Ops, c Caller, args []string, rest string) (Result, bool)
}

// may reports whether c may run s. A command c may not run is answered as one
// that does not exist (ADR-0012 point 4).
func (s spec) may(c Caller) bool {
	switch s.who {
	case whoOwner:
		return c.Operator || c.OwnsAChannel
	case whoOperator:
		return c.Operator
	}
	return true
}

// table is every command, in the order help lists them.
var table = []spec{
	{word: "help", about: "show the commands you may run"}, // run by Run itself: help reads the table
	{word: "agent", args: "<name> <message>", about: "send a message to an agent (short form: /pao <name> <message>)", run: runAgent},
	{word: "tag", args: "<tag> <message>", about: "send a message to every agent with a tag", run: runTag},
	{word: "profiles", about: "list your launch profiles and tags", who: whoAnyone, run: runPersonal},
	{word: "channels", args: "[add|set <name> <provider> <target> | remove <name>]", about: "manage channels you added", who: whoAnyone, run: runChannels},
	{word: "agents", about: "list your agents, with their visible tags and whether each is running", who: whoAnyone, run: runAgents},
	{word: "stream", args: "<agent> [channel] [level] | <agent> --clear", about: "send an agent's output to one channel (this one if none is named), at a level; --clear sends it to every channel again", who: whoOwner, run: runStream},
	{word: "bind", args: "<agent> <destination> [stderr] [level|log] [prefix]", about: "make a destination (group:<name>, private:<subject>, channel:local) follow an agent's output, or with stderr its gate questions and notices", who: whoOwner, run: runBind},
	{word: "unbind", args: "<agent> <destination> [stderr]", about: "remove a binding set with bind", who: whoOwner, run: runUnbind},
	{word: "bindings", args: "[agent]", about: "list the standing bindings, and where each was set", who: whoOwner, run: runBindings},
	{word: "spawn", args: "<profile> [name] [--tag <tag>...] [--take-over] [--seed <harvest|latest>]", about: "start an agent on this channel; operator-only flags: --take-over takes the channel from its agent until the new one ends; --seed makes its working directory from a harvest of the profile's, or its latest; you are told when it is ready", who: whoAnyone, run: runSpawn},
	{word: "start", args: "<agent>", about: "start a stopped agent", run: control("start")},
	{word: "stop", args: "<agent>", about: "stop an agent", run: control("stop")},
	{word: "restart", args: "<agent>", about: "restart an agent", run: control("restart")},
	{word: "collect", args: "<agent>", about: "collect a stopped agent", run: control("collect")},
	{word: "harvest", args: "<id> [path]", about: "show a harvest or read a file", run: control("harvest")},
	{word: "kill", args: "<agent> [--no-collect]", about: "harvest an agent's outputs, then remove it; --no-collect removes it with nothing kept", who: whoAnyone, run: runKill},
	{word: "mode", args: "<agent> [ask|auto|skip|plan]", about: "show an agent's permission mode or set it for the next action onward. A deny or ask rule comes first. Every mode asks about red. For remaining actions, ask prompts you, auto runs green and asks about yellow, skip runs green and yellow, and plan runs only reads", who: whoAnyone, run: runMode},
	{word: "file", args: "<agent> <path>", about: "send you a file from an agent's working directory", run: runFile},
	{word: "browser", args: "<agent>", about: "send you, privately, a fresh link to an agent's browser view: whoever has it sees and drives that browser until it expires", who: whoAnyone, run: runBrowser},
	{word: "view", args: "<agent> pause|resume", about: "hold an agent's output back, or send what was held and let it through again", who: whoOwner, run: runView},
	{word: "allow", args: "<question>", about: "allow what a gate question asks, once", who: whoAnyone, run: decide("allow")},
	{word: "always", args: "<question> [any]", about: "allow what a gate question asks, and remember it: exactly this, or with any for a command with any arguments", who: whoAnyone, run: decide("always")},
	{word: "deny", args: "<question> [reason]", about: "deny what a gate question asks", who: whoAnyone, run: decide("deny")},
	{word: "choose", args: "<question> <option>|leave|stop", about: "answer a menu an agent waits on: send the keys of an option by its number, send nothing, or stop the agent", who: whoOperator, run: runChoose},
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
	if !s.may(c) {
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
		if !s.may(c) {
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

func runAgents(ctx context.Context, ops Ops, c Caller, args []string, _ string) (Result, bool) {
	if len(args) > 0 {
		return Result{}, false
	}
	agents, err := ops.Agents(ctx, c.By)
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
		if err := ops.SetStream(ctx, c.By, agent, "", 0); err != nil {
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
	if err := ops.SetStream(ctx, c.By, agent, channel, level); err != nil {
		return Result{Reply: err.Error()}, true
	}
	at := "the node's level"
	if level > 0 {
		at = "level " + strconv.Itoa(level)
	}
	return Result{Reply: fmt.Sprintf("%s's output goes to %s only, at %s", agent, channel, at)}, true
}

func runView(ctx context.Context, ops Ops, c Caller, args []string, _ string) (Result, bool) {
	if len(args) != 2 || (args[1] != "pause" && args[1] != "resume") {
		return Result{}, false
	}
	if err := ops.View(ctx, c.By, args[0], args[1]); err != nil {
		return Result{Reply: err.Error()}, true
	}
	if args[1] == "pause" {
		return Result{Reply: fmt.Sprintf("%s's view is paused", args[0])}, true
	}
	return Result{Reply: fmt.Sprintf("%s's view is resumed", args[0])}, true
}

func runBrowser(ctx context.Context, ops Ops, c Caller, args []string, _ string) (Result, bool) {
	if len(args) != 1 {
		return Result{}, false
	}
	l, err := ops.BrowserLink(ctx, c.By, args[0])
	if err != nil {
		return Result{Reply: err.Error()}, true
	}
	mins := max(1, int(time.Until(l.Expires).Round(time.Minute)/time.Minute))
	return Result{Reply: fmt.Sprintf("%s's browser, for the next %d minutes (until %s UTC); ask again for a new link:\n%s",
		args[0], mins, l.Expires.UTC().Format("15:04"), l.URL), Private: true}, true
}

func runChoose(ctx context.Context, ops Ops, c Caller, args []string, _ string) (Result, bool) {
	if len(args) != 2 {
		return Result{}, false
	}
	if err := ops.Choose(ctx, c.By, args[0], args[1]); err != nil {
		return Result{Reply: err.Error()}, true
	}
	return Result{Reply: fmt.Sprintf("%s: %s", args[0], args[1])}, true
}

func decide(decision string) func(context.Context, Ops, Caller, []string, string) (Result, bool) {
	return func(ctx context.Context, ops Ops, c Caller, args []string, rest string) (Result, bool) {
		switch {
		case len(args) == 0:
			return Result{}, false
		case decision == "allow" && len(args) != 1, decision == "always" && len(args) > 2:
			return Result{}, false
		}
		_, reason := cut(rest)
		if !c.Operator && (!c.PermissionChannel || c.Person == "") {
			return Result{Reply: "answer on your permission channel"}, true
		}
		if err := ops.Decide(ctx, c.By, args[0], decision, strings.TrimSpace(reason)); err != nil {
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

// runSpawn reads /pao spawn <profile> [name] [--tag <tag>...] [--take-over] [--seed <harvest|latest>],
// the flags in either order after the names. A spawn provisions a workdir and
// waits for the agent to become ready, which can take minutes, and a channel
// handles its messages one at a time. So the command is answered at once, the
// spawn runs in the background, and its outcome is sent to the caller later.
func runSpawn(ctx context.Context, ops Ops, c Caller, args []string, _ string) (Result, bool) {
	takeOver, seed := false, ""
	var names, tags []string
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--tag" && len(names) > 0 && i+1 < len(args) && !strings.HasPrefix(args[i+1], "--"):
			i++
			tags = append(tags, args[i])
		case a == "--take-over" && !takeOver:
			takeOver = true
		case a == "--seed" && seed == "" && i+1 < len(args) && !strings.HasPrefix(args[i+1], "--"):
			seed = args[i+1]
			i++
		case strings.HasPrefix(a, "--") || takeOver || seed != "" || len(tags) > 0:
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
	if !c.Operator && (seed != "" || takeOver) {
		return Result{Reply: "only the operator can seed or take over"}, true
	}
	if c.Later == nil {
		return Result{Reply: "spawn is not available on this channel"}, true
	}
	profile, name := args[0], ""
	if len(args) == 2 {
		name = args[1]
	}
	detached := context.WithoutCancel(ctx)
	bg, cancel := context.WithTimeout(detached, spawnTimeout)
	go func() {
		got, err := ops.Spawn(bg, c.By, profile, name, c.Channel, takeOver, seed, tags...)
		cancel()
		tell, done := context.WithTimeout(detached, laterTimeout)
		defer done()
		c.Later(tell, spawned(profile, got, err))
	}()
	return Result{Reply: fmt.Sprintf("spawning an agent from profile %s; you will be told when it is ready", profile)}, true
}

// spawned is the later answer to a spawn.
func spawned(profile, name string, err error) string {
	switch {
	case err == nil:
		return fmt.Sprintf("%s is ready, spawned from profile %s", name, profile)
	case name != "":
		return fmt.Sprintf("%s was created from profile %s but is not ready: %v\nkill it with /pao kill %s", name, profile, err, name)
	default:
		return fmt.Sprintf("spawn from profile %s failed: %v", profile, err)
	}
}

// noCollect is the word that ends an agent without harvesting it (ADR-0092).
const noCollect = "--no-collect"

type controller interface {
	Control(context.Context, By, string, string, string) (Result, error)
}

func control(action string) func(context.Context, Ops, Caller, []string, string) (Result, bool) {
	return func(ctx context.Context, ops Ops, c Caller, args []string, rest string) (Result, bool) {
		if len(args) == 0 || (action != "harvest" && len(args) != 1) {
			return Result{}, false
		}
		api, ok := ops.(controller)
		if !ok {
			return Result{Reply: "agent control unavailable"}, true
		}
		_, path := cut(rest)
		result, err := api.Control(ctx, c.By, action, args[0], strings.TrimSpace(path))
		if err != nil {
			return Result{Reply: err.Error()}, true
		}
		return result, true
	}
}

func runKill(ctx context.Context, ops Ops, c Caller, args []string, _ string) (Result, bool) {
	if len(args) < 1 || len(args) > 2 || (len(args) == 2 && args[1] != noCollect) {
		return Result{}, false
	}
	k, err := ops.Kill(ctx, c.By, args[0], len(args) == 2)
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

func runMode(ctx context.Context, ops Ops, c Caller, args []string, _ string) (Result, bool) {
	if len(args) < 1 || len(args) > 2 {
		return Result{}, false
	}
	set := ""
	if len(args) == 2 {
		set = args[1]
	}
	m, err := ops.Mode(ctx, c.By, args[0], set)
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
func runFile(ctx context.Context, ops Ops, c Caller, args []string, rest string) (Result, bool) {
	if len(args) < 2 {
		return Result{}, false
	}
	agent := args[0]
	_, path := cut(rest)
	path = strings.TrimSpace(path)
	f, err := ops.File(ctx, c.By, agent, path)
	if err != nil {
		return Result{Reply: err.Error()}, true
	}
	return Result{Reply: fmt.Sprintf("%s from %s", path, agent), File: &f}, true
}

// runBind reads /pao bind <agent> <destination> [stdout|stderr] [level|log]
// [prefix]. The prefix is the rest of the line, so it may hold a space.
func runBind(ctx context.Context, ops Ops, c Caller, args []string, rest string) (Result, bool) {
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
	set, err := ops.Bind(ctx, c.By, b)
	if err != nil {
		return Result{Reply: err.Error()}, true
	}
	return Result{Reply: describeBinding(set, "follows")}, true
}

func runUnbind(ctx context.Context, ops Ops, c Caller, args []string, _ string) (Result, bool) {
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
	gone, err := ops.Unbind(ctx, c.By, b)
	if err != nil {
		return Result{Reply: err.Error()}, true
	}
	return Result{Reply: fmt.Sprintf("%s no longer follows %s's %s", gone.To, gone.Agent, streamOf(gone))}, true
}

func runBindings(ctx context.Context, ops Ops, c Caller, args []string, _ string) (Result, bool) {
	if len(args) > 1 {
		return Result{}, false
	}
	agent := ""
	if len(args) == 1 {
		agent = args[0]
	}
	bs, err := ops.Bindings(ctx, c.By, agent)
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

func runPersonal(_ context.Context, ops Ops, c Caller, args []string, _ string) (Result, bool) {
	if len(args) != 0 {
		return Result{}, false
	}
	p, ok := ops.(interface{ PersonalProfiles(By) string })
	if !ok {
		return Result{Reply: "profiles unavailable"}, true
	}
	return Result{Reply: p.PersonalProfiles(c.By)}, true
}

func runChannels(ctx context.Context, ops Ops, c Caller, args []string, _ string) (Result, bool) {
	p, ok := ops.(interface {
		PersonalChannels(context.Context, By, []string) string
	})
	if !ok {
		return Result{Reply: "channels unavailable"}, true
	}
	return Result{Reply: p.PersonalChannels(ctx, c.By, args)}, true
}
