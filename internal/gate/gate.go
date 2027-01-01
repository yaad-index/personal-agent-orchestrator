package gate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"strings"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

func bytesReader(b []byte) io.Reader { return bytes.NewReader(b) }

// Request is one action an agent is about to take.
type Request struct {
	Agent string `json:"agent"`
	Tool  string `json:"tool"`
	// Input is the tool's arguments as the backend gave them (JSON).
	Input json.RawMessage `json:"input"`
	// Note is what pao adds for the operator to read beside the action, such
	// as why a command line was not resolved. It never comes from the agent.
	Note string `json:"-"`
	// Attached is what the action carries that its input does not show, for
	// the operator to read before answering: a script's text. pao sets it
	// from what it read; it never comes from the agent's input.
	Attached string `json:"-"`
	// Described are the descriptions of the yellow and red groups naming the
	// action, which the question shows above it (ADR-0114 point 5). pao sets
	// it from its groups; it never comes from the agent.
	Described []string `json:"-"`
	// Binaries are the programs of the commands an "always" would remember,
	// when it may remember them more widely than exactly (ADR-0091); none for
	// any other action. pao sets it from the parsed commands.
	Binaries []string `json:"-"`
	// Once marks a question the operator answers for this once alone, allow or
	// deny, with nothing to remember: an upstream server's confirmation form
	// (ADR-0103). pao sets it; it never comes from the agent.
	Once bool `json:"-"`
	// Called marks a question about a call already made at an upstream
	// server, which asks to confirm it (ADR-0103), rather than an action the
	// agent is about to take. pao sets it; it never comes from the agent.
	Called bool `json:"-"`
}

// Verdict is a judge's answer.
type Verdict int

const (
	// Inconclusive means the judge could not decide; the operator is asked.
	Inconclusive Verdict = iota
	// VerdictAllow means the judge allows the action.
	VerdictAllow
	// VerdictDeny means the judge denies the action.
	VerdictDeny
)

// Judge decides an uncovered or fuzzy action ahead of the operator (ADR-0004
// point 5). It is an interface because a judge is an ordinary routing target
// (ADR-0003); the gate only needs its verdict.
type Judge interface {
	Judge(ctx context.Context, req Request) (Verdict, string, error)
}

// Answer is the operator's or agent owner's reply to a question.
type Answer struct {
	// By identifies the caller who settled a pending question.
	By    access.Subject
	Allow bool
	// Remember asks that an approval be written back into the policy.
	Remember bool
	// Scope is how much of a command an approval remembered covers
	// (ADR-0091).
	Scope  Scope
	Reason string
}

// ParseAnswer reads the operator's decision on a question: "allow", "always"
// (allow, and remember it) or "deny". rest is the rest of the answer: the
// reason a denial gives, or the scope an "always" remembers, none being
// exactly this and "any" any arguments. ok is false for any other decision, or a scope pao does not
// know.
func ParseAnswer(decision, rest string) (ans Answer, ok bool) {
	switch decision {
	case "allow":
		return Answer{Allow: true}, true
	case "always":
		scope, ok := ParseScope(rest)
		if !ok {
			return Answer{}, false
		}
		return Answer{Allow: true, Remember: true, Scope: scope}, true
	case "deny":
		return Answer{Reason: rest}, true
	}
	return Answer{}, false
}

// Asker puts a question to the operator and waits for the answer.
type Asker interface {
	Ask(ctx context.Context, req Request, canonicalInput string) (Answer, error)
}

// Decision is the gate's final answer to the backend's hook.
type Decision struct {
	Allow  bool   `json:"allow"`
	Reason string `json:"reason"`
	// Via says how it was decided: "rule", "standing", "workdir", "judge",
	// "operator", "person:<id>", "closed", "mode" or "pao" (a call pao decides again as its
	// own act).
	Via string `json:"via"`
}

// Coverage is what a task's standing authorization says of a call (ADR-0062).
type Coverage int

const (
	// NotCovered leaves the call to the gate as if there were no task: it is
	// not made under any task's standing authorization.
	NotCovered Coverage = iota
	// Covered allows the call unasked: it is in the scope of the task the
	// agent runs, which the operator authorized up front.
	Covered
	// Refused refuses the call outright, never asked: it is made under a
	// task's standing authorization that no longer holds.
	Refused
)

// Standing says whether an agent's call is made under a task's standing
// authorization (ADR-0062), and why when it is refused.
type Standing interface {
	Covers(ctx context.Context, agent, tool string) (Coverage, string)
}

// Grants are the command scopes of the tags a subject carries, which decide
// an exec call (ADR-0063, ADR-0074).
type Grants interface {
	// Reaches reports whether a tag who carries names t among its hosts: the
	// admission an exec call needs before anything else (ADR-0074 point 4).
	Reaches(who access.Subject, t action.Target) bool
	// Scope checks cmds, each on the host the call names, against the scopes
	// of the tags who carries that name that host: admitted when one admits
	// it, denied when one's not-allowed set refuses it, a deny winning
	// (ADR-0074 point 6). Unattended admits only through a tag the node
	// clears for a task's standing authorization and the task carries; a
	// deny from any carried tag still refuses it.
	Scope(who access.Subject, cmds []action.Command, unattended bool) action.Outcome
}

// Owned says whether a path is a file an agent owns, in its working directory
// or its inbox (ADR-0085, ADR-0086): one it reads, writes, copies, moves and
// removes unasked.
type Owned interface {
	Owns(agent, path string) bool
}

// fileTools are the file tools an agent's own files are allowed to, each with
// the input fields that name its files: the backends' tools that name one, and
// pao's own that copy, move and remove one (ADR-0086).
var fileTools = map[string][]string{
	"Read": {"file_path"}, "Write": {"file_path"}, "Edit": {"file_path"}, "MultiEdit": {"file_path"},
	"NotebookEdit":    {"notebook_path"},
	"pao.copy_file":   {"from", "to"},
	"pao.move_file":   {"from", "to"},
	"pao.remove_file": {"path"},
}

// ownedFile reports whether the call is a file tool on files the agent owns,
// every one it names.
func (g *Gate) ownedFile(req Request) bool {
	fields, ok := fileTools[req.Tool]
	if !ok || g.Owned == nil {
		return false
	}
	var in map[string]json.RawMessage
	if err := json.Unmarshal(req.Input, &in); err != nil {
		return false
	}
	for _, field := range fields {
		var path string
		if err := json.Unmarshal(in[field], &path); err != nil || path == "" || !g.Owned.Owns(req.Agent, path) {
			return false
		}
	}
	return true
}

// Gate decides actions. Judge may be nil (no judge configured): an uncovered
// action then goes straight to the operator.
type Gate struct {
	// Owner resolves the current owner for personal approvals.
	Owner  func(string) string
	Policy *Policy
	// Standing, when set, is consulted after the deny rules and before
	// anything else: a covered call runs unasked, a refused one is denied.
	// Nil leaves every call to the rules, the judge and the operator.
	Standing Standing
	// Grants, when set, decides an exec call's commands; nil refuses every
	// exec call.
	Grants Grants
	Judge  Judge
	Asker  Asker
	// Owned, when set, lets an agent read, write, copy, move and remove the
	// files it owns unasked (ADR-0085, ADR-0086). Nil allows nothing by it.
	Owned Owned
	// AutoAllow is the set of risk levels that need no question. Anything
	// else, including a risk level not listed, is asked.
	AutoAllow map[Risk]bool
	// Resolve looks a fetched URL's host up, to tell a fetch of the web from
	// one of this network (ADR-0090 point 4). Nil uses the system's resolver.
	Resolve func(ctx context.Context, host string) ([]netip.Addr, error)
	// AskTimeout bounds how long the operator is waited for, on every
	// question in every mode (ADR-0105 point 4). An unanswered question is a
	// denial: the gate fails closed. Zero is DefaultAskTimeout.
	AskTimeout time.Duration
	// Mode is an agent's permission mode, read afresh at each call (ADR-0094).
	// Nil runs every agent in ask mode.
	Mode func(agent string) core.Mode
	// Rejudged says which tools are calls of pao's own tools at the agent's
	// hook, which pao judges again as its own act: the hook passes them, past
	// a deny or an ask rule, and leaves the decision to that judgement, so a
	// call is decided once, by the agent's mode. Nil is none.
	Rejudged func(tool string) bool
	// Groups are the node's danger groups, each with its level (ADR-0106);
	// an action no group names is green. Nil names nothing.
	Groups []Group
	// Live, when set, gives the settings the node's configuration holds now:
	// they are read once as each decision starts, and that decision runs on
	// them to its end (ADR-0120 point 4). Nil keeps AutoAllow, AskTimeout
	// and Groups as they are.
	Live func() Settings
	// JudgeTimeout bounds how long a judge is waited for. A judge is an
	// ordinary routed agent and can be wedged; one that does not answer in time
	// counts as inconclusive, so the operator is asked instead of the decision
	// stalling. Zero means DefaultJudgeTimeout.
	JudgeTimeout time.Duration
}

// Settings are what of the gate the node's configuration sets, and a reload
// changes.
type Settings struct {
	AutoAllow  map[Risk]bool
	AskTimeout time.Duration
	Groups     []Group
	// Mode, Grants and Standing, when set, take the place of the gate's own
	// for the decision, from the same configuration as the rest.
	Mode     func(agent string) core.Mode
	Grants   Grants
	Standing Standing
}

// current is the gate as one decision sees it: with the settings in effect
// as it starts.
func (g *Gate) current() *Gate {
	if g.Live == nil {
		return g
	}
	s := g.Live()
	c := *g
	c.AutoAllow, c.AskTimeout, c.Groups = s.AutoAllow, s.AskTimeout, s.Groups
	if s.Mode != nil {
		c.Mode = s.Mode
	}
	if s.Grants != nil {
		c.Grants = s.Grants
	}
	if s.Standing != nil {
		c.Standing = s.Standing
	}
	return &c
}

// DefaultAskTimeout is how long the operator is waited for when none is set
// (ADR-0105 point 4).
const DefaultAskTimeout = 10 * time.Minute

// DefaultJudgeTimeout is how long a judge is waited for when none is set.
const DefaultJudgeTimeout = 30 * time.Second

// DefaultAutoAllow is the risk levels that auto-allow when none are configured:
// reads only.
func DefaultAutoAllow() map[Risk]bool { return map[Risk]bool{RiskRead: true} }

func (g *Gate) audience(agent string) audience {
	if g.Owner != nil && agent != "" {
		if owner := g.Owner(agent); owner != "" {
			return audience{owner, agent}
		}
	}
	return audience{}
}

// Decide returns allow or deny for the action. It never returns allow because
// of an error: a malformed request, a policy or judge failure, an operator who
// cannot be reached and an unanswered question are all denials.
func (g *Gate) Decide(ctx context.Context, req Request) Decision {
	g = g.current()
	act, err := action.Of(req.Tool, req.Input)
	if err != nil {
		return closed("the action's input could not be read: " + err.Error())
	}
	canon := act.Input

	if _, denied := g.Policy.Denies(req.Tool, canon); denied {
		return Decision{Via: "rule", Reason: "denied by policy"}
	}
	// An ask rule puts the action to the operator ahead of everything that
	// would let it run unasked, a task's standing authorization included.
	if _, ask := g.Policy.Asks(req.Tool, canon); ask {
		return g.ask(ctx, req, canon, nil)
	}
	// A call of pao's own tool at the agent's hook is judged again as pao's
	// own act, by its level and the agent's mode (ADR-0105 point 3): deciding
	// it here as well would ask about it twice, or ask about what the mode
	// runs unasked. A danger group may name the hook's name itself, though,
	// which pao's own act does not match: such a red call is still put to the
	// operator here, for this once alone (ADR-0105 point 2).
	if g.Rejudged != nil && g.Rejudged(req.Tool) {
		if level, why := g.level(req, act); level == Red {
			req.Described = g.described(req, act)
			return g.askRed(ctx, req, canon, why)
		}
		return Decision{Allow: true, Via: ViaPao, Reason: "pao decides it as its own act"}
	}
	// Plan mode refuses what does not read ahead of everything that would
	// let it run unasked; only a deny or an ask rule comes first (ADR-0094
	// point 2).
	mode := g.mode(req)
	if mode == core.ModePlan && planReaches(req.Tool) && !g.reads(ctx, req, act) {
		return planRefuses()
	}
	// A red action is put to the operator, in every mode, for this once
	// alone, ahead of an allow rule, a remembered "always" and a task's
	// standing authorization (ADR-0105 point 2), whether it runs here or on
	// another host (ADR-0106 point 5).
	level, why := g.level(req, act)
	if level > Green {
		req.Described = g.described(req, act)
	}
	if req.Tool == action.ExecAction {
		// Ahead of standing authorization, which only says the task may use
		// the tool: what the tool runs, and where, is the carried tags' to
		// admit, and their refusal comes before a red question.
		return g.exec(ctx, req, mode, level, why)
	}
	if level == Red {
		return g.askRed(ctx, req, canon, why)
	}
	if g.Standing != nil {
		switch c, why := g.Standing.Covers(ctx, req.Agent, req.Tool); c {
		case Covered:
			return Decision{Allow: true, Via: "standing", Reason: orDefault(why, "in the scope of the task it runs")}
		case Refused:
			return Decision{Via: "standing", Reason: orDefault(why, "its task's standing authorization no longer holds")}
		}
	}
	if req.Tool == action.ShellTool {
		return g.shell(ctx, req, act, mode, level)
	}
	// An agent's own files are its own to work on. A deny or ask rule, and a
	// task's refused standing, came first.
	if g.ownedFile(req) {
		return Decision{Allow: true, Via: "workdir", Reason: "its own files"}
	}
	remember := func(scope Scope, a audience) error {
		if scope != ScopeExact {
			return errNotACommand
		}
		return g.Policy.remember(req.Tool, canon, a)
	}
	if rule, ok := g.Policy.lookup(req.Tool, canon, g.audience(req.Agent)); ok {
		switch {
		case rule.Effect == EffectAllow:
			return Decision{Allow: true, Via: "rule", Reason: "allowed by policy"}
		case Runs(mode, level):
			return byMode(mode)
		case g.AutoAllow[rule.Risk]:
			// A fetch of this network's own addresses is not a read of the
			// web (ADR-0090 point 4).
			if why := g.onThisNetwork(ctx, req.Tool, canon); why != "" {
				req.Note = why
				return withNote(g.ask(ctx, req, canon, remember), why)
			}
			return Decision{Allow: true, Via: "rule", Reason: fmt.Sprintf("%s actions are allowed", rule.Risk)}
		}
		// A known but higher-risk action asks the operator directly: the policy
		// has already classified it, so there is nothing fuzzy for a judge.
		return g.ask(ctx, req, canon, remember)
	}
	if Runs(mode, level) {
		return byMode(mode)
	}
	return g.escalate(ctx, req, canon, remember)
}

// askRed puts a red action to the operator for this once alone, with why it is
// red: nothing is remembered, so the same action is asked again next time
// (ADR-0105 point 2).
func (g *Gate) askRed(ctx context.Context, req Request, canon, why string) Decision {
	req.Note, req.Once, req.Binaries = why, true, nil
	return withNote(g.ask(ctx, req, canon, nil), why)
}

// escalate takes an action no rule covers to a judge first, if there is one,
// then to the operator.
func (g *Gate) escalate(ctx context.Context, req Request, canon string, remember func(Scope, audience) error) Decision {
	if g.Judge != nil {
		v, reason, err := g.judge(ctx, req)
		switch {
		case err != nil || v == Inconclusive:
			// fall through to the operator
		case v == VerdictAllow:
			return Decision{Allow: true, Via: "judge", Reason: reason}
		default:
			return Decision{Via: "judge", Reason: orDefault(reason, "denied by the judge")}
		}
	}
	return g.ask(ctx, req, canon, remember)
}

// shell decides a shell command line (ADR-0063 point 10). The agent's mode
// runs it when it runs the line's level, whether pao resolved the line or not
// (ADR-0105 point 2, ADR-0104 point 3). Otherwise only command rules admit it,
// each command on its own: a regular expression or a risk level never does,
// though a deny or ask rule still fences it. A line pao could not resolve is
// never let through unasked; it goes to the operator with the reason, and an
// unanswered question refuses it (point 4, ADR-0004 point 3). An "always"
// remembers each command, never the line as a pattern.
func (g *Gate) shell(ctx context.Context, req Request, act action.Action, mode core.Mode, level Level) Decision {
	if Runs(mode, level) {
		return byMode(mode)
	}
	if r := act.Refused; r != nil {
		req.Note = "pao could not resolve the line, so no rule can allow it: " + r.Error()
		return withNote(g.ask(ctx, req, act.Input, nil), req.Note)
	}
	// A line of plain calls that only read is a read (ADR-0090).
	if g.AutoAllow[RiskRead] && action.ReadsOnly(act.Commands) {
		return Decision{Allow: true, Via: "rule", Reason: "it only reads"}
	}
	remember := func(scope Scope, a audience) error {
		return g.Policy.rememberCommands(req.Tool, act.Commands, scope, a)
	}
	if unpinned(act.Commands) {
		// The shell carries no script "always": a path does not fix the
		// bytes it runs (ADR-0064 point 1, ADR-0063 point 7).
		remember = nil
	} else if g.Policy.admitsCommands(req.Tool, act.Commands, g.audience(req.Agent)) {
		return Decision{Allow: true, Via: "rule", Reason: "allowed by policy"}
	} else {
		req.Binaries = binaries(act.Commands)
	}
	return g.escalate(ctx, req, act.Input, remember)
}

// unpinned reports whether any of cmds runs a file named by its path, a
// script or a program, rather than a program found by name or a script by the
// hash of bytes pao holds: what a path names can change between one run and
// the next, so an "always" for it would cover whatever it later holds.
func unpinned(cmds []action.Command) bool {
	for _, c := range cmds {
		if (c.Script != "" && !strings.HasPrefix(c.Script, "sha256:")) || strings.Contains(c.Binary, "/") {
			return true
		}
	}
	return false
}

// exec decides an exec call (ADR-0063, ADR-0064, ADR-0074). It names a host,
// or it is refused, never asked: the exec tool runs nothing locally (point 1).
// The host must be one a tag the caller carries names, or it is refused,
// whatever an earlier "always" remembered (point 4). The carried tags' scopes
// then decide the command: one a not-allowed set refuses is refused outright,
// and one no scope admits goes to the operator with the reason, never through
// a task's standing authorization or a judge. Only a command a scope admits,
// or one an earlier "always" remembered for this host, may run unasked, and
// the first only under a task's standing authorization, admitted again by the
// tags cleared for it (point 6); otherwise the operator is asked, as for any
// action.
func (g *Gate) exec(ctx context.Context, req Request, mode core.Mode, level Level, why string) Decision {
	act, err := action.OfExec(req.Tool, req.Input)
	if err != nil {
		return closed("the action's input could not be read: " + err.Error())
	}
	if act.Target == nil {
		return Decision{Via: "exec", Reason: act.Refused.Error()}
	}
	if g.Grants == nil {
		return closed("no command grants are configured")
	}
	who := access.Agent(req.Agent)
	if !g.Grants.Reaches(who, *act.Target) {
		return Decision{Via: "grant", Reason: notReached(*act.Target)}
	}
	if r := act.Refused; r != nil {
		req.Note = "pao could not resolve the command, so no grant can admit it: " + r.Error()
		return withNote(g.ask(ctx, req, act.Input, nil), req.Note)
	}
	o := g.Grants.Scope(who, act.Commands, false)
	if o.Effect == action.Denied {
		return Decision{Via: "grant", Reason: o.Reason.Error()}
	}
	if level == Red {
		return g.askRed(ctx, req, act.Input, why)
	}
	remember := func(scope Scope, a audience) error {
		return g.Policy.rememberCommands(req.Tool, act.Commands, scope, a)
	}
	var caveat string
	switch {
	case act.Script != nil && act.Script.RunsOthers:
		// Its hash does not cover all the code it runs (ADR-0064 point 3).
		remember = nil
		caveat = "; the script runs other files, which its hash does not cover, so it cannot be remembered"
	case unpinned(act.Commands):
		// A script or program on the host, named by its path: nothing fixes
		// its bytes (ADR-0063 point 7).
		remember = nil
		caveat = "; it runs a file named by its path, which does not fix the bytes it runs, so it cannot be remembered"
	}
	if remember != nil && g.Policy.admitsCommands(req.Tool, act.Commands, g.audience(req.Agent)) {
		return Decision{Allow: true, Via: "rule", Reason: "allowed by policy"}
	}
	if remember != nil {
		req.Binaries = binaries(act.Commands)
	}
	if o.Effect != action.Admitted {
		req.Note = "the grant does not admit it: " + o.Reason.Error() + caveat
		return withNote(g.ask(ctx, req, act.Input, remember), req.Note)
	}
	if g.Standing != nil {
		switch c, why := g.Standing.Covers(ctx, req.Agent, req.Tool); c {
		case Covered:
			if g.Grants.Scope(who, act.Commands, true).Effect == action.Admitted {
				return Decision{Allow: true, Via: "standing", Reason: orDefault(why, "in the scope of the task it runs")}
			}
			// Admitted only by a tag not cleared to run unattended: the
			// operator is asked, as on an attended run.
		case Refused:
			return Decision{Via: "standing", Reason: orDefault(why, "its task's standing authorization no longer holds")}
		}
	}
	// Admitted by a grant, which is its fence: the mode runs it at a level it
	// runs (ADR-0105 point 2).
	if Runs(mode, level) {
		return byMode(mode)
	}
	return g.escalate(ctx, req, act.Input, remember)
}

// notReached is why an exec call to a host no carried tag names is refused.
func notReached(t action.Target) string {
	return fmt.Sprintf("no tag you carry reaches %s", t)
}

// withNote adds note to a decision the gate closed, so the agent is told why
// it was not let through unasked.
func withNote(d Decision, note string) Decision {
	if !d.Allow && d.Via == "closed" {
		d.Reason += "; " + note
	}
	return d
}

// judge asks the judge with its own time limit.
func (g *Gate) judge(ctx context.Context, req Request) (Verdict, string, error) {
	timeout := g.JudgeTimeout
	if timeout <= 0 {
		timeout = DefaultJudgeTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	type answer struct {
		v      Verdict
		reason string
		err    error
	}
	done := make(chan answer, 1)
	go func() {
		v, reason, err := g.Judge.Judge(ctx, req)
		done <- answer{v, reason, err}
	}()
	select {
	case a := <-done:
		return a.v, a.reason, a.err
	case <-ctx.Done():
		// A judge that ignores its context cannot hold the decision up either.
		return Inconclusive, "", ctx.Err()
	}
}

// ask puts the action to the operator. remember writes an "always" answer
// back; nil means none is: not for an action an ask rule matched, since the
// ask rule comes before any allow and would ask again, so an allow written
// back would only look like it holds, and not for a line pao could not
// resolve, which no rule can allow.
func (g *Gate) ask(ctx context.Context, req Request, canon string, remember func(Scope, audience) error) Decision {
	if g.Asker == nil {
		return closed("no operator is configured to approve this action")
	}
	timeout := g.AskTimeout
	if timeout <= 0 {
		timeout = DefaultAskTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	ans, err := g.Asker.Ask(ctx, req, canon)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return closed("no operator answer arrived in time")
		}
		return closed("the operator could not be asked: " + err.Error())
	}
	via := orDefault(ans.By.String(), "operator")
	actor := via
	if via == "operator" {
		actor = "the operator"
	}
	approved := "approved by " + actor
	if !ans.Allow {
		return Decision{Via: via, Reason: orDefault(ans.Reason, "denied by "+actor)}
	}
	if req.Once {
		return Decision{Allow: true, Via: via, Reason: approved + " for this once"}
	}
	if ans.Remember && remember == nil {
		return Decision{Allow: true, Via: via, Reason: approved + " for this once: no rule can allow it unasked"}
	}
	if ans.Remember {
		var a audience
		if ans.By.Kind == access.KindPerson {
			a = audience{ans.By.Name, req.Agent}
		}
		if err := remember(ans.Scope, a); errors.Is(err, errNotACommand) {
			return Decision{Allow: true, Via: via, Reason: approved + " for this once: only a command is remembered with a scope"}
		} else if err != nil {
			// The action is approved for this once; only the write-back failed.
			return Decision{Allow: true, Via: via, Reason: approved + " (not remembered: " + err.Error() + ")"}
		}
	}
	return Decision{Allow: true, Via: via, Reason: approved}
}

// Confirm puts an upstream server's confirmation form to the operator, for the
// call req names, as a question answered for this once: allow or deny, never
// remembered (ADR-0103 point 3). Attached carries the server's message. No
// answer within the ask timeout refuses it.
func (g *Gate) Confirm(ctx context.Context, req Request) Decision {
	g = g.current()
	act, err := action.Of(req.Tool, req.Input)
	if err != nil {
		return closed("the action's input could not be read: " + err.Error())
	}
	req.Once, req.Called = true, true
	req.Binaries = nil
	return g.ask(ctx, req, act.Input, nil)
}

// Denied reports whether a deny rule refuses the action, and why. It is the
// whole of the gate for the operator's own act: the operator is never asked,
// but a deny binds them as it binds an agent (ADR-0062 point 5). An input that
// cannot be read is refused, as Decide refuses it.
func (g *Gate) Denied(tool string, input json.RawMessage) (string, bool) {
	g = g.current()
	canon, err := action.Canonical(input)
	if err != nil {
		return "the action's input could not be read: " + err.Error(), true
	}
	if _, denied := g.Policy.Denies(tool, canon); denied {
		return "denied by policy", true
	}
	if tool == action.ExecAction {
		return g.execDenied(tool, input)
	}
	return "", false
}

// execDenied is Denied for an exec call: one that names no host, or a host no
// tag the operator carries names, is refused, as is a command a carried tag's
// not-allowed set refuses (ADR-0063 point 6, ADR-0074 point 4).
func (g *Gate) execDenied(tool string, input json.RawMessage) (string, bool) {
	act, err := action.OfExec(tool, input)
	switch {
	case err != nil:
		return "the action's input could not be read: " + err.Error(), true
	case act.Target == nil:
		return act.Refused.Error(), true
	case g.Grants == nil:
		return "no command grants are configured", true
	case !g.Grants.Reaches(access.Operator, *act.Target):
		return notReached(*act.Target), true
	case act.Refused != nil:
		return "", false
	}
	if o := g.Grants.Scope(access.Operator, act.Commands, false); o.Effect == action.Denied {
		return o.Reason.Error(), true
	}
	return "", false
}

func closed(reason string) Decision {
	return Decision{Via: "closed", Reason: reason}
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}
