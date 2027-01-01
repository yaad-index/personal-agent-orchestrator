// Package gate is the approval gate (ADR-0004): every agent action is decided
// at the tool-call boundary, before it runs, as allow or deny. An action is
// mapped to a risk level by a policy of rules; a low-risk one auto-allows, a
// higher-risk or uncovered one is escalated (a judge first, the operator
// last), and the gate fails closed throughout. What the operator approves can
// be written back into the policy so the same request is covered next time.
package gate

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sync"

	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
)

// Risk is how consequential an action is (ADR-0004 point 2).
type Risk string

const (
	RiskRead        Risk = "read"
	RiskPrivate     Risk = "private"
	RiskShared      Risk = "shared"
	RiskPublic      Risk = "public"
	RiskDestructive Risk = "destructive"
)

// Valid reports whether r is a known risk level.
func (r Risk) Valid() bool {
	switch r {
	case RiskRead, RiskPrivate, RiskShared, RiskPublic, RiskDestructive:
		return true
	}
	return false
}

// Effect is an explicit decision a rule can force, whatever the risk.
type Effect string

const (
	// EffectNone leaves the decision to the rule's risk level.
	EffectNone Effect = ""
	// EffectAllow always allows a matching action.
	EffectAllow Effect = "allow"
	// EffectDeny always denies a matching action.
	EffectDeny Effect = "deny"
	// EffectAsk always asks the operator about a matching action, even one a
	// task's standing authorization would run unasked.
	EffectAsk Effect = "ask"
)

// audience confines a personal approval to an agent and its owner.
// The zero value denotes a node rule.
type audience struct {
	Owner string `json:"owner"`
	Agent string `json:"agent"`
}

func (r Rule) appliesTo(a audience) bool {
	return r.Personal == nil || *r.Personal == a
}

// Rule maps an action to a risk level or forces a decision. Rules are checked
// in order and the first match wins, so a deny placed before a broader allow
// holds.
type Rule struct {
	Personal *audience `json:"personal,omitempty"`
	// Tool is the tool's name; it must match exactly.
	Tool string `json:"tool"`
	// Match is a regular expression over the action's canonical input (the
	// tool's arguments as JSON with sorted keys). Empty matches every input.
	Match string `json:"match,omitempty"`
	// Risk is the risk level the action maps to.
	Risk Risk `json:"risk,omitempty"`
	// Effect forces a decision regardless of risk.
	Effect Effect `json:"effect,omitempty"`
	// Source records where the rule came from: "builtin", "operator" (written
	// back from an approval) or "config".
	Source string `json:"source,omitempty"`
	// Command makes this a component rule for a shell command, or for a
	// command an exec tool runs (ADR-0063 point 3): it allows exactly this
	// command, every component equal, and nothing else. Such a command is
	// admitted only by component rules, never by a regular expression or a
	// risk level (point 10).
	Command *action.Command `json:"command,omitempty"`
	// Scope is how much of Command the rule allows: exactly it, or it with
	// any arguments (ADR-0091). Only a command rule has one.
	Scope Scope `json:"scope,omitempty"`

	re *regexp.Regexp
}

// Check reports whether the rule is well formed, as loading a policy checks it.
func (r Rule) Check() error { return r.compile() }

func (r *Rule) compile() error {
	if r.Personal != nil && (r.Personal.Owner == "" || r.Personal.Agent == "" || !r.remembered()) {
		return errors.New("invalid personal approval")
	}
	if r.Tool == "" {
		return errors.New("rule has no tool")
	}
	if r.Command == nil && r.Scope != ScopeExact {
		return fmt.Errorf("rule for %q: only a command rule has a scope", r.Tool)
	}
	if r.Command != nil {
		switch {
		case !r.Scope.Valid():
			return fmt.Errorf("rule for %q: unknown scope %q", r.Tool, r.Scope)
		case !commandTool(r.Tool):
			return fmt.Errorf("rule for %q: a command rule is for %s or an exec tool", r.Tool, action.ShellTool)
		case r.Match != "" || r.Risk != "":
			return fmt.Errorf("rule for %q: a command rule has no match or risk", r.Tool)
		case r.Effect != EffectAllow:
			return fmt.Errorf("rule for %q: a command rule allows", r.Tool)
		case r.Command.Binary == "":
			return fmt.Errorf("rule for %q: a command rule names a binary", r.Tool)
		}
		return nil
	}
	if r.Risk == "" && r.Effect == EffectNone {
		return fmt.Errorf("rule for %q has neither a risk nor an effect", r.Tool)
	}
	if r.Risk != "" && !r.Risk.Valid() {
		return fmt.Errorf("rule for %q: unknown risk %q", r.Tool, r.Risk)
	}
	if r.Effect != EffectNone && r.Effect != EffectAllow && r.Effect != EffectDeny && r.Effect != EffectAsk {
		return fmt.Errorf("rule for %q: unknown effect %q", r.Tool, r.Effect)
	}
	if r.Match != "" {
		re, err := regexp.Compile(r.Match)
		if err != nil {
			return fmt.Errorf("rule for %q: match: %w", r.Tool, err)
		}
		r.re = re
	}
	return nil
}

func (r *Rule) matches(tool, input string) bool {
	if r.Tool != tool || r.Command != nil {
		// a command rule is matched against parsed commands only
		return false
	}
	return r.re == nil || r.re.MatchString(input)
}

// Policy is the ordered rule set. It is accruing data, not a table baked into
// the code (ADR-0004 point 6): it is loaded from a file and grows as the
// operator approves actions. Safe for concurrent use.
type Policy struct {
	mu    sync.RWMutex
	path  string
	rules []Rule
	// builtin is how many rules at the end of rules are builtin: never stored.
	builtin int
	// Dropped are the stored rules loading took out: those for exec tools
	// that no longer exist (ADR-0074 point 5), and remembered approvals of a
	// command with a scope this pao does not know (ADR-0091).
	Dropped []Rule
}

// Builtin returns the rules every policy starts with: tools that only read.
// ToolSearch is the backend loading the definitions of tools it was already
// given, such as an MCP server's; calling one of them is gated on its own. A
// web search and a fetch of the web read it (ADR-0090 point 3); a fetch of
// this network's own addresses is asked all the same (point 4).
func Builtin() []Rule {
	var rs []Rule
	for _, t := range []string{"Read", "Glob", "Grep", "LS", "TodoWrite", "ToolSearch", WebSearchTool, WebFetchTool} {
		rs = append(rs, Rule{Tool: t, Risk: RiskRead, Source: "builtin"})
	}
	return rs
}

// LoadPolicy reads the policy file at path (a missing file is an empty
// policy) and puts the builtin rules after whatever it holds, so a stored
// deny can precede a builtin allow. extra are further builtin rules, the node's
// own: they come after Builtin's and are never stored.
func LoadPolicy(path string, extra ...Rule) (*Policy, error) {
	p := &Policy{path: path}
	b, err := os.ReadFile(path)
	switch {
	case err == nil:
		dec := json.NewDecoder(bytesReader(b))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&p.rules); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	case errors.Is(err, os.ErrNotExist):
	default:
		return nil, err
	}
	if err := p.dropLegacyExec(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	p.dropUnknownScopes()
	stored := len(p.rules)
	for i := range p.rules {
		if err := p.rules[i].compile(); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	if err := p.SetBuiltin(extra...); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(p.Dropped) > 0 {
		if err := p.persist(p.rules[:stored]); err != nil {
			return nil, fmt.Errorf("%s: dropping lapsed rules: %w", path, err)
		}
	}
	return p, nil
}

// SetBuiltin puts the builtin rules, the read-only tools and extra, in place
// of those the policy has, after its stored rules. A reload gives it the rules
// of the configuration it put in effect (ADR-0120 point 4). Nothing changes
// when a rule does not compile.
func (p *Policy) SetBuiltin(extra ...Rule) error {
	tail := append(Builtin(), extra...)
	for i := range tail {
		tail[i].Source = "builtin"
		if action.LegacyExec(tail[i].Tool) {
			return fmt.Errorf("a rule for %s, an exec tool removed for the one %s tool (ADR-0074 point 5): write it for %s, matching the host", tail[i].Tool, action.ExecAction, action.ExecAction)
		}
		if err := tail[i].compile(); err != nil {
			return err
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.rules = append(p.rules[:len(p.rules)-p.builtin:len(p.rules)-p.builtin], tail...)
	p.builtin = len(tail)
	return nil
}

// dropLegacyExec takes out of the stored rules those for the per-grant exec
// tools ADR-0074 point 5 removed. A deny or an ask for one is refused: it
// would no longer match, so it would lapse without a word, and a lapsed deny
// fails open. Anything else for one, a remembered "always" in either form
// included, is dropped and kept in Dropped, for the caller to report.
func (p *Policy) dropLegacyExec() error {
	var errs []error
	kept := p.rules[:0]
	for _, r := range p.rules {
		if !action.LegacyExec(r.Tool) {
			kept = append(kept, r)
			continue
		}
		if r.Effect == EffectDeny || r.Effect == EffectAsk {
			errs = append(errs, fmt.Errorf("a %s rule for %s (match %q), an exec tool removed for the one %s tool (ADR-0074 point 5), would no longer match anything: rewrite it for %s, matching the host, or remove it", r.Effect, r.Tool, r.Match, action.ExecAction, action.ExecAction))
			continue
		}
		p.Dropped = append(p.Dropped, r)
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	p.rules = kept
	return nil
}

// dropUnknownScopes takes out of the stored rules the remembered approvals of
// a command with a scope this pao does not know, as one written by a later
// version leaves after a rollback, and keeps them in Dropped for the caller to
// report. Only a command rule that allows has a scope, so what lapses is a
// grant, asked again, never a restriction; any other rule with an unknown
// scope is left to fail loading.
func (p *Policy) dropUnknownScopes() {
	kept := p.rules[:0]
	for _, r := range p.rules {
		if r.Command != nil && r.Effect == EffectAllow && !r.Scope.Valid() {
			p.Dropped = append(p.Dropped, r)
			continue
		}
		kept = append(kept, r)
	}
	p.rules = kept
}

// Lookup returns the first rule matching the action.
func (p *Policy) Lookup(tool, canonicalInput string) (Rule, bool) {
	return p.lookup(tool, canonicalInput, audience{})
}
func (p *Policy) lookup(tool, canonicalInput string, a audience) (Rule, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	for i := range p.rules {
		if p.rules[i].appliesTo(a) && p.rules[i].matches(tool, canonicalInput) {
			return p.rules[i], true
		}
	}
	return Rule{}, false
}

// Reads reports whether the first rule that classifies the action's risk
// reads it as a read. An allow says what runs, not what the action is, so it is
// passed over.
func (p *Policy) Reads(tool, canonicalInput string) bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	for i := range p.rules {
		if p.rules[i].Risk != "" && p.rules[i].matches(tool, canonicalInput) {
			return p.rules[i].Risk == RiskRead
		}
	}
	return false
}

// Denies returns the first deny rule matching the action, wherever it stands
// in the order: a deny overrides every allow, a remembered approval included,
// and binds the operator too (ADR-0062 point 5).
func (p *Policy) Denies(tool, canonicalInput string) (Rule, bool) {
	return p.first(EffectDeny, tool, canonicalInput)
}

// Asks returns the first ask rule matching the action, wherever it stands in
// the order: the operator is asked about it even where an allow, a risk level
// or a task's standing authorization would let it run unasked. Only a deny
// comes before it.
func (p *Policy) Asks(tool, canonicalInput string) (Rule, bool) {
	return p.first(EffectAsk, tool, canonicalInput)
}

func (p *Policy) first(effect Effect, tool, canonicalInput string) (Rule, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	for i := range p.rules {
		if p.rules[i].Effect == effect && p.rules[i].matches(tool, canonicalInput) {
			return p.rules[i], true
		}
	}
	return Rule{}, false
}

// commandTool reports whether tool's calls are commands, decided by command
// rules: the shell, and the exec tool.
func commandTool(tool string) bool {
	return tool == action.ShellTool || tool == action.ExecAction
}

// AdmitsCommands reports whether a command rule for tool allows each of cmds.
func (p *Policy) AdmitsCommands(tool string, cmds []action.Command) bool {
	return p.admitsCommands(tool, cmds, audience{})
}
func (p *Policy) admitsCommands(tool string, cmds []action.Command, a audience) bool {
	if len(cmds) == 0 {
		return false
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	for _, c := range cmds {
		if !p.admitsLocked(tool, c, ScopeExact, a) {
			return false
		}
	}
	return true
}

// admitsLocked reports whether a command rule for tool allows everything a
// rule remembering c with scope would: one at least as wide that covers it.
func (p *Policy) admitsLocked(tool string, c action.Command, scope Scope, a audience) bool {
	c = within(c, scope)
	return slices.ContainsFunc(p.rules, func(r Rule) bool {
		return r.appliesTo(a) && r.Command != nil && r.Tool == tool && wider(r.Scope, scope) && covers(*r.Command, r.Scope, c)
	})
}

// wider reports whether scope a covers at least what scope b does.
func wider(a, b Scope) bool { return a == ScopeAny || b == ScopeExact }

// RememberCommands writes back an operator approval of tool's commands, each
// with scope (ADR-0091): a command rule for each that no rule already allows
// as widely, persisted before it takes effect. The rule keeps of each command
// what its scope does: no arguments for any.
func (p *Policy) RememberCommands(tool string, cmds []action.Command, scope Scope) error {
	return p.rememberCommands(tool, cmds, scope, audience{})
}
func (a audience) personal() *audience {
	if a == (audience{}) {
		return nil
	}
	return &a
}
func (p *Policy) rememberCommands(tool string, cmds []action.Command, scope Scope, a audience) error {
	if !scope.Valid() {
		return fmt.Errorf("unknown scope %q", scope)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	var add []Rule
	seen := map[string]bool{}
	for _, c := range cmds {
		c = within(c, scope)
		canon := c.Canonical()
		if seen[canon] || p.admitsLocked(tool, c, scope, a) {
			continue
		}
		seen[canon] = true
		add = append(add, Rule{Personal: a.personal(), Tool: tool, Command: &c, Scope: scope, Effect: EffectAllow, Source: SourceOperator})
	}
	if len(add) == 0 {
		return nil
	}
	if err := p.persist(append(p.storedLocked(), add...)); err != nil {
		return err
	}
	n := len(p.rules) - p.builtin
	p.rules = append(p.rules[:n:n], append(add, p.rules[n:]...)...)
	return nil
}

// Remember writes back an operator approval: a rule that allows exactly this
// tool with exactly this input. It goes before the builtin rules and is
// persisted before it takes effect, so an approval is never remembered only in
// memory.
func (p *Policy) Remember(tool, canonicalInput string) error {
	return p.remember(tool, canonicalInput, audience{})
}
func (p *Policy) remember(tool, canonicalInput string, a audience) error {
	r := Rule{Personal: a.personal(), Tool: tool, Match: "^" + regexp.QuoteMeta(canonicalInput) + "$", Effect: EffectAllow, Source: SourceOperator}
	if err := r.compile(); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	// The same question answered "always" twice, as when an agent asked it
	// twice before the first answer, is remembered once.
	if slices.ContainsFunc(p.rules, func(o Rule) bool {
		return o.appliesTo(a) && o.remembered() && o.Tool == r.Tool && o.Command == nil && o.Match == r.Match
	}) {
		return nil
	}
	stored := p.storedLocked()
	stored = append(stored, r)
	if err := p.persist(stored); err != nil {
		return err
	}
	// Insert ahead of the builtin tail.
	n := len(p.rules) - p.builtin
	p.rules = append(p.rules[:n:n], append([]Rule{r}, p.rules[n:]...)...)
	return nil
}

// SourceOperator marks a rule written back from an operator's approval.
const SourceOperator = "operator"

// remembered reports whether r is an approval written back by Remember or
// RememberCommands: an allow from the operator. A rule the operator wrote into
// the file by hand under another source, and every deny and ask, is not one.
func (r Rule) remembered() bool {
	return r.Source == SourceOperator && r.Effect == EffectAllow
}

// Fences returns the stored deny and ask rules, in the order they are checked:
// the rules in the policy file that refuse an action or put it to the
// operator. The node's own rules, which are never stored, are not among them.
func (p *Policy) Fences() []Rule {
	p.mu.RLock()
	defer p.mu.RUnlock()
	var out []Rule
	for _, r := range p.rules[:len(p.rules)-p.builtin] {
		if r.Effect == EffectDeny || r.Effect == EffectAsk {
			r.re = nil
			out = append(out, r)
		}
	}
	return out
}

// Remembered returns the approvals the operator asked to be remembered, in
// the order they are checked.
func (p *Policy) Remembered() []Rule {
	p.mu.RLock()
	defer p.mu.RUnlock()
	var out []Rule
	// a file may hold the same approval more than once; it is one approval,
	// and Forget takes back every copy
	seen := map[string]bool{}
	for _, r := range p.rules[:len(p.rules)-p.builtin] {
		if r.Personal != nil || !r.remembered() {
			continue
		}
		key := r.Tool + "\x00" + r.Match
		if r.Command != nil {
			key += "\x00" + r.Command.Canonical() + "\x00" + string(r.Scope)
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		r.re = nil
		out = append(out, r)
	}
	return out
}

// Forget takes back a node-wide remembered approval of tool: the one with exactly this
// match, or with cmd, the command rule for exactly that command with scope.
// Every copy of it goes, and the file is written before the policy changes, as
// when it was remembered. It reports whether there was one. Only a remembered
// approval is forgotten: a deny, an ask, a rule from the configuration or a
// builtin one is never touched here.
func (p *Policy) Forget(tool, match string, cmd *action.Command, scope Scope) (bool, error) {
	same := func(r Rule) bool {
		if r.Personal != nil || !r.remembered() || r.Tool != tool {
			return false
		}
		if cmd == nil {
			return r.Command == nil && r.Match == match
		}
		return r.Command != nil && r.Command.Canonical() == cmd.Canonical() && r.Scope == scope
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	stored := p.storedLocked()
	kept := slices.DeleteFunc(slices.Clone(stored), same)
	if len(kept) == len(stored) {
		return false, nil
	}
	if err := p.persist(kept); err != nil {
		return false, err
	}
	n := len(p.rules) - p.builtin
	p.rules = append(slices.DeleteFunc(p.rules[:n:n], same), p.rules[n:]...)
	return true, nil
}

// storedLocked returns the rules that belong in the file: everything but the
// builtin tail.
func (p *Policy) storedLocked() []Rule {
	n := len(p.rules) - p.builtin
	out := make([]Rule, n)
	copy(out, p.rules[:n])
	return out
}

func (p *Policy) persist(rules []Rule) error {
	if p.path == "" {
		return nil
	}
	b, err := json.MarshalIndent(rules, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p.path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p.path), ".policy-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), p.path)
}
