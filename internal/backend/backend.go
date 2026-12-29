// Package backend is how a coding-agent harness is brought in to run agents
// (ADR-0011): a backend adapter is compiled in behind one contract, and the
// table of them is one explicit map (package builtin), as channel adapters are.
//
// The adapter decides what an agent loads when it starts (ADR-0025). By default
// an agent's context comes only from its profile and from pao; a profile opens
// a category of the node user's own environment by naming it, and a backend
// whose adapter cannot shut a category out is refused for a profile that does
// not open it.
package backend

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// Category is one part of the node user's environment a backend could load
// (ADR-0025 point 3).
type Category string

// The categories, in the order they are named to an operator.
const (
	// Instructions are user-level and ancestor instruction files.
	Instructions Category = "instructions"
	// MCP is user-scope MCP servers and account connectors.
	MCP Category = "mcp"
	// Skills are the user's skills and commands.
	Skills Category = "skills"
	// Settings are the user's settings files, with the hooks and plugins they
	// enable.
	Settings Category = "settings"
	// Memory is what the backend remembers across sessions on its own.
	Memory Category = "memory"
)

// Categories is every category.
var Categories = []Category{Instructions, MCP, Skills, Settings, Memory}

// Variables the node starts every agent with that an adapter's MCP
// configuration refers to: the address of the node's MCP endpoint and the
// agent's own token for it. The backend reads them when it starts, so the
// command itself carries no secret.
const (
	EnvMCPURL     = "PAO_MCP_URL"
	EnvAgentToken = "PAO_AGENT_TOKEN"
)

// Launch is what the node gives an adapter to start an agent.
type Launch struct {
	// ManagedHooks requests a gate mounted inside a private namespace.
	ManagedHooks bool
	// ProxyEnv names the variables supplied by the confined egress proxy.
	// ProxyFiles are its public trust files. Neither contains secret values.
	ProxyEnv, ProxyFiles []string
	Loopback             bool
	// PolicyMounted verifies the requested system policy in this running
	// agent's namespace. Only the daemon supplies it during readiness checks.
	PolicyMounted func(SystemPolicy) bool
	// MCPServer is the name the backend gives pao's MCP server, which the
	// gate's rules for pao's tools are written against.
	MCPServer string
	// MCPURL is the node endpoint for local settings. It contains no credentials.
	MCPURL string
	// Hook is the shell command the backend runs before each tool call: pao's
	// gate hook.
	Hook string
	// HookTimeout is how long the backend waits for the hook.
	HookTimeout time.Duration
	// Login says the agent is given its account's login at pao's proxy
	// (ADR-0111): every variable that would outrank it is unset in its launch.
	Login bool
	// StatusLine is the shell command a backend that has a status line runs
	// to draw it: pao's, which reports the account's limits (ADR-0110). Empty
	// installs none.
	StatusLine string
	// Home is the node user's home directory.
	Home string
	// Memory is the agent's memory folder, from its tags, as it sees it: a
	// backend with an auto-memory of its own keeps it there (ADR-0116 point
	// 2). Empty names none.
	Memory string
	// MemorySource identifies the backing folder on the host. Never expose it to the agent.
	MemorySource string
}

// For is the launch of an agent of p: the gate hook told which backend runs
// it, so it reads and answers in that backend's format.
func (l Launch) For(p core.Profile) Launch {
	if l.Hook != "" {
		l.Hook += " --backend=" + ShellQuote(p.Backend)
	}
	if l.StatusLine != "" {
		l.StatusLine += " --backend=" + ShellQuote(p.Backend)
	}
	return l
}

// ShellQuote quotes s as one word for a POSIX shell.
func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// Start is how an agent is started: the shell command, and the environment
// entries (KEY=value) it gets besides those the node gives every agent.
type Start struct {
	// Policy is required even if project settings are not placed.
	Policy  *SystemPolicy
	Command string
	Env     []string
	// Project offers a read-only settings directory for a confined agent.
	// Configured agents can fall back to Command. For a provisioned
	// directory this mount is mandatory and covers any source settings
	// in that directory for the lifetime of the session (ADR-0033).
	Project *ProjectSettings
}

// SystemPolicy is a single adapter-rendered file mounted beneath /etc
// only in the worker's namespace. The administrator's policy takes precedence.
type SystemPolicy struct {
	Path string
	Data []byte
}

// ProjectSettings is the selected adapter's contribution to an
// agent home. Files are relative to one directory the adapter keeps.
// Command is used only with those files mounted for this run.
type ProjectSettings struct {
	// Policy requires a provisioned workdir and a confined project mount.
	Policy *SystemPolicy
	Dir    string
	Files  map[string][]byte
	// ProvisionedMasks names other top-level dot directories this adapter
	// loads from a checkout. Only provisioned agents see them empty
	// and read-only. Configured projects retain their own files.
	ProvisionedMasks []string
	Command          string
}

// Adapter is one backend compiled into the build.
type Adapter interface {
	// Isolates lists the categories the adapter can shut out.
	Isolates() []Category
	// Owned returns the options the adapter owns that command sets itself.
	Owned(command string) []string
	// Command returns how to start the profile: its startup command with the
	// adapter's options added, and the environment the adapter sets. Together
	// they shut out every category the profile does not inherit and give the
	// agent pao's MCP configuration and gate hook.
	Command(p core.Profile, l Launch) (Start, error)
}

// ToolDisabler is an adapter whose backend can be started with only some of
// its own built-in tools (ADR-0119): Command turns off what the profile's tools
// form turns off, but never a tool in PaoNeeds.
type ToolDisabler interface {
	// BuiltinTools are the backend's built-in tools, as of ToolsVersion. A
	// name outside them is refused at load (ADR-0119 point 3).
	BuiltinTools() []string
	// ToolsVersion names the backend version BuiltinTools was taken from.
	ToolsVersion() string
	// PaoNeeds are the built-in tools without which pao's own tools cannot be
	// reached. No form turns them off (ADR-0119 point 4).
	PaoNeeds() []string
}

// Sandboxer is an adapter whose startup command carries the backend's own
// sandbox mode, which a tag may set (#914). A backend without one does not
// implement it, and a tag's sandbox is refused for a profile on that backend.
type Sandboxer interface {
	// SandboxModes are the modes a tag may set, least permissive first.
	SandboxModes() []string
	// SandboxIn splits command into the mode its sandbox options set, empty
	// when it sets none, and the command without them.
	SandboxIn(command string) (mode, rest string)
	// WithSandbox returns command with the sandbox options of mode in place of
	// the ones it carries. A mode outside SandboxModes is an error.
	WithSandbox(command, mode string) (string, error)
}

// SwitchSharer is a ToolDisabler whose backend turns some of its tools off
// only together, by one switch: each group is such a set of tools.
type SwitchSharer interface {
	SharedSwitches() [][]string
}

// ToolBase is the tool a tools.disable entry names: Bash for Bash(git *).
func ToolBase(name string) string {
	base, _, _ := strings.Cut(name, "(")
	return base
}

// ToolsOff is what p's tools form turns off on a's backend, with the tools pao
// needs left on, and those of them the form would have turned off. A disable
// entry is kept as given, a rule included.
func ToolsOff(p core.Profile, a ToolDisabler) (off, kept []string) {
	needs := a.PaoNeeds()
	if on, ok := p.KeptTools(); ok {
		for _, t := range a.BuiltinTools() {
			switch {
			case slices.Contains(on, t):
			case slices.Contains(needs, t):
				kept = append(kept, t)
			default:
				off = append(off, t)
			}
		}
		return off, kept
	}
	for _, t := range p.DisabledTools() {
		if slices.Contains(needs, ToolBase(t)) {
			if !slices.Contains(kept, ToolBase(t)) {
				kept = append(kept, ToolBase(t))
			}
			continue
		}
		off = append(off, t)
	}
	return off, kept
}

// ToolsOn is the only built-in tools p leaves on with a, the tools pao needs
// among them, when p's form is keep or disable: all; ok is false for any other
// form, which leaves on every tool it does not name.
func ToolsOn(p core.Profile, a ToolDisabler) (on []string, ok bool) {
	keep, ok := p.KeptTools()
	if !ok {
		return nil, false
	}
	for _, t := range a.BuiltinTools() {
		if slices.Contains(keep, t) || slices.Contains(a.PaoNeeds(), t) {
			on = append(on, t)
		}
	}
	return on, true
}

// Builtins is what an agent's tools form leaves it of its backend's built-in
// tools, as pao lists them, for the operator to see (ADR-0119 point 5).
type Builtins struct {
	// On are the built-in tools the agent has, in part where Limited names
	// a rule for one.
	On []string
	// Off are the tools turned off whole.
	Off []string
	// Limited are the disable entries that are rules: the tool stays on,
	// less what the rule denies.
	Limited []string
	// Kept are the tools the form would have turned off, left on because
	// pao's own tools are reached through them (point 4).
	Kept []string
	// Form is "disable", "all" or "keep"; "" when nothing is turned off.
	Form string
	// FromDefault says the form is the node's default, not the profile's own.
	FromDefault bool
	// Version names the backend version the list was taken from.
	Version string
}

// Builtins describes p's built-in tools on its backend, with d, the node's
// default form, applied where p gives none; false for a backend whose
// adapter cannot turn its tools off, which has no list.
func (t Table) Builtins(p core.Profile, d core.Tools) (Builtins, bool) {
	a, ok := t[p.Backend].(ToolDisabler)
	if !ok {
		return Builtins{}, false
	}
	eff := p.WithToolDefaults(d)
	off, kept := ToolsOff(eff, a)
	b := Builtins{Kept: kept, Version: a.ToolsVersion(), On: []string{}, Off: []string{}, Limited: []string{}}
	for _, name := range off {
		if ToolBase(name) != name {
			b.Limited = append(b.Limited, name)
			continue
		}
		b.Off = append(b.Off, name)
	}
	// A tool its backend turns off by a switch it shares goes off with the
	// rest of that switch's tools, named or not.
	if ss, ok := a.(SwitchSharer); ok {
		for _, group := range ss.SharedSwitches() {
			if !slices.ContainsFunc(group, func(t string) bool { return slices.Contains(b.Off, t) }) {
				continue
			}
			for _, t := range group {
				if !slices.Contains(b.Off, t) {
					b.Off = append(b.Off, t)
				}
			}
		}
	}
	for _, name := range a.BuiltinTools() {
		if !slices.Contains(b.Off, name) {
			b.On = append(b.On, name)
		}
	}
	switch {
	case eff.Tools.All:
		b.Form = "all"
	case eff.Tools.Keep != nil:
		b.Form = "keep"
	case len(eff.DisabledTools()) > 0:
		b.Form = "disable"
	}
	b.FromDefault = b.Form != "" && !p.Tools.Set()
	return b, true
}

// checkTools refuses a tools form a's backend cannot keep: any at all where it
// cannot turn its tools off (ADR-0025 point 4), and a name it does not have.
func checkTools(p core.Profile, a Adapter) error {
	keep, keeps := p.KeptTools()
	off := p.DisabledTools()
	if !keeps && len(off) == 0 {
		return nil
	}
	td, can := a.(ToolDisabler)
	if !can {
		// A tool the profile turns off that the backend would still give the
		// agent is a promise pao could not keep (ADR-0025 point 4).
		what := "tools.disable names " + strings.Join(off, ", ")
		switch {
		case p.Tools.All:
			what = "tools.disable is all"
		case keeps:
			what = "tools.keep is set"
		}
		return fmt.Errorf("%s, but the %q backend cannot turn its tools off: use a backend that can, or give an empty tools.disable", what, p.Backend)
	}
	field, names := "disable", off
	if keeps {
		field, names = "keep", keep
	}
	for _, name := range names {
		if !slices.Contains(td.BuiltinTools(), ToolBase(name)) {
			return fmt.Errorf("tools.%s names %q, which is not a built-in tool of the %q backend as pao lists them for %s: a tool newer than that needs pao to list it", field, name, p.Backend, td.ToolsVersion())
		}
	}
	return nil
}

// WorkspaceBinder enforces the workspace selected by a node account.
type WorkspaceBinder interface{ BindsWorkspace() }

var workspaceID = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

// ValidWorkspaceID accepts a single canonical UUID, never a list of workspaces.
func ValidWorkspaceID(id string) bool { return workspaceID.MatchString(id) }

// Table maps a profile's backend name to its adapter.
type Table map[string]Adapter

// Prompt is a question a backend may stop at while it starts, before it is
// ready, and the keys that answer it.
type Prompt struct {
	// About names the question, for the log.
	About string
	// Pattern matches the pane while the question is shown.
	Pattern *regexp.Regexp
	// Keys are the terminal keys that answer it, sent in order.
	Keys []string
	// Tries is how many times the keys may be sent while it stays shown; zero
	// means once. Set it only where the pattern names the state the keys apply
	// in, so a second send can never give another answer.
	Tries int
}

// Prompter is an adapter whose backend may stop at a question on starting that
// pao answers: a backend's own first-run check that no one is at the terminal to
// answer (ADR-0033 point 6). It returns the questions to answer for p; for a
// provisioned profile, only those it keeps safe to answer, such as trusting a
// directory whose settings it shuts out.
type Prompter interface {
	Prompts(p core.Profile) []Prompt
}

// Prompts returns the start-up questions of p's backend to answer for p, none
// when its adapter has none.
func (t Table) Prompts(p core.Profile) []Prompt {
	if a, ok := t[p.Backend].(Prompter); ok {
		return a.Prompts(p)
	}
	return nil
}

// Egresser is an adapter whose backend must reach hosts of its own to run at
// all, such as its model's API. Behind the egress plane (ADR-0049) those hosts
// are passed for every profile on the backend, so an agent is never cut off
// from its own model; any other host a profile reaches it names itself.
type Egresser interface {
	PassHosts(p core.Profile) []string
}

// Pass returns the hosts p reaches untouched behind the egress plane: its
// backend's own, then the ones its profile names, each once.
func (t Table) Pass(p core.Profile) []string {
	var out []string
	if a, ok := t[p.Backend].(Egresser); ok {
		out = append(out, a.PassHosts(p)...)
	}
	for _, h := range p.Egress.Pass {
		if !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	return out
}

// Inherits reports which categories p opens, and refuses a name that is not a
// category or is named twice.
func Inherits(p core.Profile) (map[Category]bool, error) {
	out := map[Category]bool{}
	for _, name := range p.Inherit {
		c := Category(name)
		if !slices.Contains(Categories, c) {
			return nil, fmt.Errorf("inherit: %q is not a category (have: %s)", name, names(Categories))
		}
		if out[c] {
			return nil, fmt.Errorf("inherit: %q is named twice", name)
		}
		out[c] = true
	}
	return out, nil
}

// ProfileChecker validates adapter-specific requirements before a template
// or instance can be used. A template has no instance name or workdir.
type ProfileChecker interface {
	CheckProfile(core.Profile) error
}

// CheckMemoryMount checks a profile once its effective tags select a memory
// folder. An adapter can restrict which profiles support native memory.
func (t Table) CheckMemoryMount(p core.Profile) error {
	if checker, ok := t[p.Backend].(interface{ CheckMemoryMount(core.Profile) error }); ok {
		return checker.CheckMemoryMount(p)
	}
	return nil
}

// ErrConfiguredOnly indicates a valid configured runtime that cannot run
// inside a fresh private directory without additional backend settings.
var ErrConfiguredOnly = errors.New("configured agents only")

// Check reports whether p can be started as ADR-0025 requires: its inherit list
// names only categories, its command sets none of the options its backend's
// adapter owns, and the adapter can shut out every category p does not
// inherit. A backend with no adapter in this build can shut out nothing.
func (t Table) Check(p core.Profile) error {
	inherits, err := Inherits(p)
	if err != nil {
		return err
	}
	a, ok := t[p.Backend]
	if p.ProvisionedLogin {
		if _, supported := a.(ProvisionedLogin); !p.Provisioned || !supported {
			return fmt.Errorf("backend %q does not support profile login", p.Backend)
		}
	}
	if p.WorkspaceID != "" {
		if _, can := a.(WorkspaceBinder); !can {
			return fmt.Errorf("the %q backend cannot enforce account workspace_id", p.Backend)
		}
	}
	if err := checkTools(p, a); err != nil {
		return err
	}
	var can []Category
	if ok {
		can = a.Isolates()
		if owned := a.Owned(p.Startup.Command); len(owned) > 0 {
			return fmt.Errorf("startup.command sets %s, which the %q backend adapter sets itself; remove %s", strings.Join(owned, ", "), p.Backend, pronoun(len(owned)))
		}
	}
	var cannot []Category
	for _, c := range Categories {
		if !inherits[c] && !slices.Contains(can, c) {
			cannot = append(cannot, c)
		}
	}
	if len(cannot) == 0 {
		if checker, ok := a.(ProfileChecker); ok {
			return checker.CheckProfile(p)
		}
		return nil
	}
	why := fmt.Sprintf("the %q backend adapter cannot shut out", p.Backend)
	if !ok {
		why = fmt.Sprintf("backend %q has no adapter in this build, so pao can shut out nothing; it cannot shut out", p.Backend)
	}
	return fmt.Errorf("%s %s, which the profile does not inherit: add %s to inherit, or use a backend that can", why, names(cannot), pronoun(len(cannot)))
}

// Command returns how to start p: as its adapter says, or for a backend with no
// adapter with its own command, which Check allows only when p inherits every
// category. It checks p first, so a profile that changed since it was loaded is
// not started on a guarantee pao cannot keep.
func (t Table) Command(p core.Profile, l Launch) (Start, error) {
	if err := t.Check(p); err != nil {
		return Start{}, err
	}
	a, ok := t[p.Backend]
	if !ok {
		return Start{Command: p.Startup.Command}, nil
	}
	s, err := a.Command(p, l)
	if err != nil {
		return Start{}, err
	}
	if s.Project != nil {
		k, ok := a.(Keeper)
		if !ok || !slices.Contains(k.KeptDirs(), s.Project.Dir) {
			return Start{}, errors.New("backend settings must use a directory kept by the selected adapter")
		}
	}
	return s, nil
}

// ErrNoHook is a launch with no gate hook to install.
var ErrNoHook = errors.New("no gate hook command to install")

func names(cs []Category) string {
	s := make([]string, len(cs))
	for i, c := range cs {
		s[i] = string(c)
	}
	return strings.Join(s, ", ")
}

func pronoun(n int) string {
	if n == 1 {
		return "it"
	}
	return "them"
}

// Resumer identifies a recorded session that Command can reopen by ResumeID.
// Implementations must reject missing or ambiguous bindings before shutdown.
type Resumer interface {
	ResumeSession(core.Profile, Launch) (string, error)
}
