package core

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
)

// ReservedNames are sender names pao itself speaks as. An agent must not carry
// one: what an agent reads is the `[sender]: text` line, so an agent named like
// pao or the operator could pass its words off as theirs.
var ReservedNames = []string{"pao", "operator"}

// CommandWords are the words of pao's chat commands (ADR-0026 point 9). An agent
// must not carry one as its name: "/pao <name> <message>" addresses an agent, so an
// agent named like a command could never be reached that way. The command table
// is checked against this list.
var CommandWords = []string{"agent", "agents", "allow", "always", "bind", "bindings", "browser", "channel", "channels", "choose", "collect", "deny", "file", "harvest", "help", "kill", "mode", "profiles", "restart", "spawn", "start", "stop", "stream", "tag", "tags", "unbind", "view"}

// Profile is the agent-intrinsic configuration of one agent (ADR-0001 point 4).
// Only the fields the built milestones consume are present; later milestones
// add the per-backend specifics ADR-0011 lists (transcript, hooks, startup).
type Profile struct {
	// ResumeID is set only on the launch copy, never in configuration.
	ResumeID     string        `yaml:"-" json:"-"`
	Description  string        `yaml:"description,omitempty" json:",omitempty"`
	Model        string        `yaml:"model,omitempty" json:",omitempty"`
	LaunchTools  []string      `yaml:"launch_tools,omitempty" json:"-"`
	Fresh        WorkdirSource `yaml:"workdir_source,omitempty" json:"-"`
	ShareLogin   bool          `yaml:"share_login,omitempty" json:"-"`
	TemplateName string        `yaml:"-" json:",omitempty"`
	// Name addresses exactly one agent. Names are unique within a node.
	Name string `yaml:"name"`
	// Tags address a capability or role; every agent carrying the tag matches.
	Tags []string `yaml:"tags"`
	// Backend names the coding-agent harness that runs this agent.
	Backend string `yaml:"backend"`
	// Workdir is the directory the agent runs in: the home pao provisions
	// for it (ADR-0121 point 4). Its backend loads none of the settings in
	// that directory (ADR-0033 point 1).
	Workdir string `yaml:"workdir"`
	// TempDir is the agent's own temp folder, beside its workdir, that pao
	// makes when it spawns the agent and removes when the agent ends (#1153):
	// the agent's TMPDIR. Empty gives it none, as for a configured agent.
	TempDir string `yaml:"-" json:",omitempty"`
	// Startup is the backend's startup procedure (ADR-0007 point 2).
	Startup Startup `yaml:"startup"`
	// Transcript says where the backend writes its transcript and how to read
	// it (ADR-0008, ADR-0011).
	Transcript Transcript `yaml:"transcript"`
	// ProvisionedLogin records an explicit request for the owning user's workspace.
	// The effective owner and workspace are checked separately on restoration.
	ProvisionedLogin bool `yaml:"-" json:",omitempty"`
	// Levels overrides DefaultLevels per kind (ADR-0008 point 2). Kinds it
	// leaves out keep their default level.
	Levels Levels `yaml:"levels"`
	// Egress is where the agent's calls may go when it runs behind the egress
	// plane (ADR-0049).
	Egress EgressProfile `yaml:"egress"`
	// Inherit names the categories of the node user's own environment the agent
	// loads (ADR-0025 point 3). With none, it loads only its profile's and pao's.
	Inherit []string `yaml:"inherit"`
	// Tools is what the profile turns off of its backend's own tools.
	Tools Tools `yaml:"tools"`
	// Prompts are questions the backend stops at while it starts, each with
	// the keys that answer it (ADR-0065 point 15): what this template knows of
	// its backend's menus, answered after its adapter's own.
	Prompts []StartPrompt `yaml:"prompts"`
	// Blocking is a regular expression over the pane that matches while the
	// backend waits on a menu of any kind (ADR-0067 point 2). A menu it
	// matches that no prompt answers is put to the operator.
	Blocking string `yaml:"blocking"`
	// Account names the account the agent draws on (ADR-0015 point 3), one of
	// the node's configured accounts. The account's credential stays in the
	// orchestrator config, never here (ADR-0015 point 4).
	Account string `yaml:"account"`
	// WorkspaceID is resolved from the selected account. A profile cannot
	// substitute a different provider identity.
	WorkspaceID string `yaml:"-" json:"-"`
	// LoginOwner opts into the service user's native login through the named account.
	LoginOwner string `yaml:"-" json:"-"`
	// User is the subject the agent belongs to. Only a channel the same subject
	// owns may be the agent's (ADR-0058 point 9); an agent with no user has no
	// channel.
	User string `yaml:"user"`
	// MessagePrefix is how a message the agent reads carries its sender, in
	// place of the node's setting: off, name or channel (ADR-0058 point 10).
	MessagePrefix string `yaml:"message_prefix"`
	// Budget is how the agent's headroom is judged from its account's figure.
	Budget BudgetRule `yaml:"budget"`
	// Compact is how the backend is compacted and its context usage read
	// (ADR-0069 point 1): the template's.
	Compact CompactHowTo `yaml:"compact"`
	// CompactPolicy is when the agent is compacted and what it is asked to do
	// first (ADR-0069 point 2): the agent's own. None, the default, never
	// compacts it.
	CompactPolicy CompactPolicy `yaml:"compact_policy"`
	// Instructions is the file, relative to the working directory, that the
	// backend reads as its instructions at the start of a session (ADR-0070
	// point 3): the template's. pao lists an agent's skills there. None: an
	// agent of the template can carry no skills.
	Instructions string `yaml:"instructions"`
	// Mode is the agent's permission mode (ADR-0094): the agent's own, never a
	// template's. Empty sets none.
	Mode Mode `yaml:"mode"`
}

// The windows of an account's figure a budget rule may weigh.
const (
	WindowWeek     = "week"
	WindowFiveHour = "five_hour"
)

// BudgetRule is how an agent's headroom is judged from its account's figure
// (ADR-0035): the windows weighed, and the share each must keep above. Its zero
// value weighs every window with a floor of 0, so any share left in each is
// headroom. It has no bearing on an unmetered account.
type BudgetRule struct {
	// Windows names the windows weighed; empty weighs them all.
	Windows []string `yaml:"windows"`
	// Floor is the share, in percent, each weighed window must keep above.
	Floor float64 `yaml:"floor"`
}

// Validate reports whether the rule names known windows, each once, and a floor
// from 0 up to but not including 100.
func (r BudgetRule) Validate() error {
	seen := map[string]bool{}
	for _, w := range r.Windows {
		if w != WindowWeek && w != WindowFiveHour {
			return fmt.Errorf("window %q is not one of %s, %s", w, WindowWeek, WindowFiveHour)
		}
		if seen[w] {
			return fmt.Errorf("window %q is named twice", w)
		}
		seen[w] = true
	}
	if r.Floor < 0 || r.Floor >= 100 {
		return fmt.Errorf("floor %v must be at least 0 and below 100", r.Floor)
	}
	return nil
}

// Weighs reports whether the rule weighs window w.
func (r BudgetRule) Weighs(w string) bool {
	return len(r.Windows) == 0 || slices.Contains(r.Windows, w)
}

// Transcript locates and names the format of a backend's transcript.
type Transcript struct {
	// Format names the reader for the backend's transcript format.
	Format string `yaml:"format"`
	// Path is the transcript file, or a directory whose most recently written
	// .jsonl file is the live transcript.
	Path string `yaml:"path"`
}

// EffectiveLevels returns the profile's levels: the defaults with the profile's
// own entries laid over them.
func (p Profile) EffectiveLevels() Levels {
	out := DefaultLevels()
	for k, v := range p.Levels {
		out[k] = v
	}
	return out
}

// Startup declares how a backend is brought to a ready prompt.
type Startup struct {
	// Command is the shell command that starts the backend in the terminal.
	Command string `yaml:"command"`
	// ReadyPattern is an optional regular expression that also counts the pane
	// as ready. Readiness is read by shape, a pane at its input prompt, so
	// this is not needed and a stale one does no harm.
	ReadyPattern string `yaml:"ready_pattern"`
	// ReadyTimeout bounds how long startup may take before the operator is
	// shown the pane instead.
	ReadyTimeout time.Duration `yaml:"ready_timeout"`
}

// HasTag reports whether the profile carries tag.
func (p Profile) HasTag(tag string) bool {
	for _, t := range p.Tags {
		if t == tag {
			return true
		}
	}
	return false
}

// State is the lifecycle state the registry tracks for an agent.
type State int

const (
	// Stopped means no running agent exists for the profile.
	Stopped State = iota
	// Running means a ready agent exists and can receive input.
	Running
)

func (s State) String() string {
	if s == Running {
		return "running"
	}
	return "stopped"
}

// TargetKind says how an input addresses its destination (ADR-0003 point 2).
type TargetKind int

const (
	// ByName addresses one specific agent.
	ByName TargetKind = iota + 1
	// ByTag addresses every agent carrying the tag.
	ByTag
)

// Target is the explicit address of an input. Selecting a destination for an
// input that names none is deferred by ADR-0003 and is not modelled here.
type Target struct {
	Kind  TargetKind
	Value string
}

// MessageKind says what a message is (ADR-0010 point 1).
type MessageKind string

const (
	// MessageContent is ordinary content from a human or an agent.
	MessageContent MessageKind = "content"
	// MessageSystemEvent is a message pao raised itself (an approval prompt, a
	// control-plane alert, an expanded reminder).
	MessageSystemEvent MessageKind = "system_event"
)

// Format says how a message's text is written (ADR-0050 point 1).
type Format string

const (
	// FormatPlain is text shown as it is. A message that names no format is
	// plain.
	FormatPlain Format = ""
	// FormatMarkdown is an agent's own words: Markdown, which a channel shows in
	// its own native formatting.
	FormatMarkdown Format = "markdown"
)

// Attachment is a normalized attachment. The normalization format is left open
// by ADR-0010; this is the minimal common shape.
type Attachment struct {
	Name string
	MIME string
	// Ref locates the content (a path or a store key), never the content itself.
	Ref string
}

// Reaction is who reacted to a message with which emoji (ADR-0010 point 4).
type Reaction struct {
	By    string
	Emoji string
}

// Action is one choice offered with a message (ADR-0027 point 1): a short label
// and the typed command it stands for. A channel that shows buttons draws it as
// one; a press is that command from whoever pressed.
type Action struct {
	Label   string
	Command string
}

// Message is the source-agnostic message pao carries across all sources
// (ADR-0010 point 1). The agent reads only Line(); everything else is
// orchestrator-side.
type Message struct {
	// ID is pao's identifier for the message, assigned when it is stored.
	ID     string
	Time   time.Time
	Sender string
	Kind   MessageKind
	Text   string
	// Channel is the channel the message came in on, where it came in on one.
	Channel string
	// Format is how Text is written. Only an agent's own words are Markdown;
	// what pao or a human writes is plain (ADR-0050 point 2).
	Format Format
	// Reply is the ID of the message this one answers, if any.
	Reply       string
	Attachments []Attachment
	Reactions   []Reaction
	// Actions are the choices offered with the message. Every action is also a
	// command the text names, so a channel that shows no buttons loses nothing.
	Actions []Action
	// Label, when set, is shown to the human before the text in place of the
	// sender's name: a standing binding's prefix (ADR-0029 point 5). It is never
	// stored and an agent never reads it.
	Label string
	// Notice, on pao's own notice to a person, is its level and what it is
	// about (ADR-0148): it decides where the notice goes and is written to
	// the person's operational folder. It is never stored with the message.
	Notice *Notice `json:"-"`
}

// Line renders the message as the one line the agent reads: `[sender]: text`
// (ADR-0001 point 4).
func (m Message) Line() string { return "[" + m.Sender + "]: " + m.Text }

// The ways a message can carry its sender to the agent (ADR-0058 point 10).
const (
	// PrefixOff shows the text alone. It is the default.
	PrefixOff = "off"
	// PrefixName shows the sender's name first, as `[name]: text`.
	PrefixName = "name"
	// PrefixChannel shows the sender and the channel the message came in on,
	// as `[name@channel]: text`; one that came in on no channel as PrefixName.
	PrefixChannel = "channel"
)

// Prefixes are the values a message prefix may take.
var Prefixes = []string{PrefixOff, PrefixName, PrefixChannel}

// LineWith renders the message as the agent reads it under a prefix setting;
// an empty one is PrefixOff.
func (m Message) LineWith(prefix string) string {
	switch {
	case prefix == PrefixName, prefix == PrefixChannel && m.Channel == "":
		return m.Line()
	case prefix == PrefixChannel:
		return "[" + m.Sender + "@" + m.Channel + "]: " + m.Text
	}
	return m.Text
}

// Shown renders the message as a human is shown it: after its label where it has
// one; pao's own after its mark, `(pao): text`, or `(pao)(level): text` for a
// notice (#1052); otherwise as Line.
func (m Message) Shown() string {
	switch {
	case m.Label != "":
		return m.Label + " " + m.Text
	case m.Sender == Pao:
		return m.Mark() + ": " + m.Text
	}
	return m.Line()
}

// Pao is the name pao speaks as. No agent may take it.
const Pao = "pao"

// PaoMark is how a message of pao's own is marked in chat. Parentheses, unlike
// square brackets, need no escaping on any channel, so the mark shows as
// written everywhere (#1052).
const PaoMark = "(" + Pao + ")"

// Mark is what Shown puts before the text of pao's own message, without the
// colon: PaoMark, followed for a notice by its level, as `(pao)(warn)`. It is
// empty for a message pao does not mark: another sender's, or one shown after
// its label.
func (m Message) Mark() string {
	switch {
	case m.Label != "" || m.Sender != Pao:
		return ""
	case m.Notice != nil:
		return PaoMark + "(" + m.Notice.Level.String() + ")"
	}
	return PaoMark
}

// BoldMark is the part at the start of Shown that a channel shows bold: the
// mark of pao's notice, `(pao)(level)`, so a notice stands apart from the
// rest of the conversation (#1052). It is empty for every other message.
func (m Message) BoldMark() string {
	if m.Notice == nil {
		return ""
	}
	return m.Mark()
}

// FromPao renders a line of pao's own as a person is shown it, marked the way
// every message pao sends a person is: `(pao): text`. Empty text stays empty:
// there is nothing to mark.
func FromPao(text string) string {
	if text == "" {
		return ""
	}
	return Message{Sender: Pao, Text: text}.Shown()
}

// Launcher brings an agent up from its profile and returns once the agent is
// ready to receive input, or with the reason it is not (ADR-0007 point 2).
type Launcher interface {
	Launch(ctx context.Context, p Profile) error
}

// Deliverer hands a message to a running agent (the terminal-in half of
// ADR-0001 point 3).
type Deliverer interface {
	Deliver(ctx context.Context, p Profile, m Message) error
}

var (
	// ErrNoTarget is returned for an input that names no target.
	ErrNoTarget = errors.New("input names no target")
	// ErrNoMatch is returned when a target matches no registered agent the
	// requester may reach: the two are told in the same words (ADR-0012 point 4).
	ErrNoMatch = errors.New("target matches no agent you may reach")
	// ErrUnavailable marks a refusal that is nobody's fault and clears on its
	// own, such as a folder another agent holds read-write for now: a task that
	// meets it waits and is tried again, it does not fail (#851).
	ErrUnavailable = errors.New("not available yet")
)

// MountHeld identifies a read-write conflict independently of the fresh
// worker name generated for each dispatch attempt.
type MountHeld struct {
	Folder string
	Holder string
}

func (e *MountHeld) Error() string {
	return fmt.Sprintf("%v: folder %s is held read-write by agent %q", ErrUnavailable, e.Folder, e.Holder)
}

func (*MountHeld) Unwrap() error { return ErrUnavailable }

// Tools says which of the backend's own built-in tools an agent is given
// (#179, ADR-0119). The tools pao offers through its MCP surface are granted
// separately (ADR-0016). It takes one form: Disable, All or Keep.
type Tools struct {
	// Disable names the tools turned off, as the backend names them. Left out,
	// the node's profile defaults apply; given, even as an empty list, it
	// replaces them.
	Disable *[]string `yaml:"disable"`
	// All turns every built-in tool off: `disable: all`.
	All bool `yaml:"-"`
	// Keep names the only built-in tools left on.
	Keep *[]string `yaml:"keep"`
}

// UnmarshalYAML reads disable as a list of names or as the word all.
func (t *Tools) UnmarshalYAML(unmarshal func(any) error) error {
	var list struct {
		Disable *[]string `yaml:"disable"`
		Keep    *[]string `yaml:"keep"`
	}
	err := unmarshal(&list)
	if err == nil {
		*t = Tools{Disable: list.Disable, Keep: list.Keep}
		return nil
	}
	var all struct {
		Disable string    `yaml:"disable"`
		Keep    *[]string `yaml:"keep"`
	}
	if unmarshal(&all) != nil {
		return err
	}
	if all.Disable != "all" {
		return fmt.Errorf("tools.disable: %q is neither a list of tool names nor all", all.Disable)
	}
	*t = Tools{All: true, Keep: all.Keep}
	return nil
}

// Set reports whether t gives a form of its own, which then replaces the
// node's default.
func (t Tools) Set() bool { return t.Disable != nil || t.All || t.Keep != nil }

// Clone gives an agent its own tool lists, preserving explicit empty lists.
func (t Tools) Clone() Tools {
	if t.Disable != nil {
		list := slices.Clone(*t.Disable)
		t.Disable = &list
	}
	if t.Keep != nil {
		list := slices.Clone(*t.Keep)
		t.Keep = &list
	}
	return t
}

// WithToolDefaults is p with the node's default tools applied: the profile's
// own form where it gives one, the default otherwise.
func (p Profile) WithToolDefaults(d Tools) Profile {
	if !p.Tools.Set() && d.Set() {
		p.Tools = d.Clone()
	}
	return p
}

// DisabledTools is the list of tools p turns off by name, empty when it turns
// off none that way.
func (p Profile) DisabledTools() []string {
	if p.Tools.Disable == nil {
		return nil
	}
	return *p.Tools.Disable
}

// KeptTools is the list of the only tools p leaves on, and whether p gives
// one. `disable: all` is an empty list.
func (p Profile) KeptTools() ([]string, bool) {
	switch {
	case p.Tools.All:
		return []string{}, true
	case p.Tools.Keep != nil:
		return *p.Tools.Keep, true
	}
	return nil, false
}

// StartPrompt is a question a backend stops at while it starts, and the keys
// that answer it.
type StartPrompt struct {
	// About names the question, for the log.
	About string `yaml:"about"`
	// Match is a regular expression over the pane while the question is shown.
	Match string `yaml:"match"`
	// Keys are the terminal keys that answer it, sent in order: a key's name,
	// such as Enter or Down, or one letter or digit.
	Keys []string `yaml:"keys"`
	// Tries is how many times the keys may be sent while the question stays
	// shown; zero means once.
	Tries int `yaml:"tries"`
}

// WorkdirSource describes the contents of a new private working directory.
type WorkdirSource struct {
	Git   *GitSource        `yaml:"git,omitempty"`
	Files map[string]string `yaml:"files,omitempty"`
}

type GitSource struct {
	URL string `yaml:"url"`
	Ref string `yaml:"ref,omitempty"`
	Dir string `yaml:"dir,omitempty"`
}
