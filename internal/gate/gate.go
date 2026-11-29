package gate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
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

// Answer is the operator's reply to a question.
type Answer struct {
	Allow bool
	// Remember asks that an approval be written back into the policy.
	Remember bool
	Reason   string
}

// ParseAnswer reads the operator's decision on a question: "allow", "always"
// (allow, and remember it) or "deny", with the reason a denial gives. ok is false
// for any other decision.
func ParseAnswer(decision, reason string) (ans Answer, ok bool) {
	switch decision {
	case "allow":
		return Answer{Allow: true}, true
	case "always":
		return Answer{Allow: true, Remember: true}, true
	case "deny":
		return Answer{Reason: reason}, true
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
	// Via says how it was decided: "rule", "standing", "judge", "operator" or
	// "closed".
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

// Grants checks the commands an exec tool would run against the command grant
// behind it (ADR-0063): admitted, denied by its not-allowed set, or not
// admitted, with the reason.
type Grants interface {
	Scope(tool string, cmds []action.Command) action.Outcome
}

// Gate decides actions. Judge may be nil (no judge configured): an uncovered
// action then goes straight to the operator.
type Gate struct {
	Policy *Policy
	// Standing, when set, is consulted after the deny rules and before
	// anything else: a covered call runs unasked, a refused one is denied.
	// Nil leaves every call to the rules, the judge and the operator.
	Standing Standing
	// Grants, when set, decides an exec tool's commands; nil refuses every
	// exec call.
	Grants Grants
	Judge  Judge
	Asker  Asker
	// AutoAllow is the set of risk levels that need no question. Anything
	// else, including a risk level not listed, is asked.
	AutoAllow map[Risk]bool
	// AskTimeout bounds how long the operator is waited for. An unanswered
	// question is a denial: the gate fails closed.
	AskTimeout time.Duration
	// JudgeTimeout bounds how long a judge is waited for. A judge is an
	// ordinary routed agent and can be wedged; one that does not answer in time
	// counts as inconclusive, so the operator is asked instead of the decision
	// stalling. Zero means DefaultJudgeTimeout.
	JudgeTimeout time.Duration
}

// DefaultJudgeTimeout is how long a judge is waited for when none is set.
const DefaultJudgeTimeout = 30 * time.Second

// DefaultAutoAllow is the risk levels that auto-allow when none are configured:
// reads only.
func DefaultAutoAllow() map[Risk]bool { return map[Risk]bool{RiskRead: true} }

// Decide returns allow or deny for the action. It never returns allow because
// of an error: a malformed request, a policy or judge failure, an operator who
// cannot be reached and an unanswered question are all denials.
func (g *Gate) Decide(ctx context.Context, req Request) Decision {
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
	if _, exec := action.ExecTag(req.Tool); exec {
		// Ahead of standing authorization, which only says the task may use
		// the tool: what the tool runs is the grant's to admit.
		return g.exec(ctx, req)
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
		return g.shell(ctx, req, act)
	}
	remember := func() error { return g.Policy.Remember(req.Tool, canon) }
	if rule, ok := g.Policy.Lookup(req.Tool, canon); ok {
		switch {
		case rule.Effect == EffectAllow:
			return Decision{Allow: true, Via: "rule", Reason: "allowed by policy"}
		case g.AutoAllow[rule.Risk]:
			return Decision{Allow: true, Via: "rule", Reason: fmt.Sprintf("%s actions are allowed", rule.Risk)}
		}
		// A known but higher-risk action asks the operator directly: the policy
		// has already classified it, so there is nothing fuzzy for a judge.
		return g.ask(ctx, req, canon, remember)
	}
	return g.escalate(ctx, req, canon, remember)
}

// escalate takes an action no rule covers to a judge first, if there is one,
// then to the operator.
func (g *Gate) escalate(ctx context.Context, req Request, canon string, remember func() error) Decision {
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

// shell decides a shell command line (ADR-0063 point 10). Only command rules
// admit it, each command on its own: a regular expression or a risk level
// never does, though a deny or ask rule still fences it. A line pao could not
// resolve is never let through unasked; it goes to the operator with the
// reason, and an unanswered question refuses it (point 4, ADR-0004 point 3).
// An "always" remembers each command, never the line as a pattern.
func (g *Gate) shell(ctx context.Context, req Request, act action.Action) Decision {
	if r := act.Refused; r != nil {
		req.Note = "pao could not resolve the line, so no rule can allow it: " + r.Error()
		return withNote(g.ask(ctx, req, act.Input, nil), req.Note)
	}
	remember := func() error { return g.Policy.RememberCommands(req.Tool, act.Commands) }
	if unpinned(act.Commands) {
		// The shell carries no script "always": a path does not fix the
		// bytes it runs (ADR-0064 point 1, ADR-0063 point 7).
		remember = nil
	} else if g.Policy.AdmitsCommands(req.Tool, act.Commands) {
		return Decision{Allow: true, Via: "rule", Reason: "allowed by policy"}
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

// exec decides an exec tool's call (ADR-0063, ADR-0064). The grant behind the
// tool is always the admission: a command its not-allowed set refuses is
// refused outright, and one it does not admit goes to the operator with the
// reason, never through a task's standing authorization or a judge. Only a
// command the grant admits, or one an earlier "always" remembered for this
// tool, may run unasked, and the first only under a task's standing
// authorization; otherwise the operator is asked, as for any action.
func (g *Gate) exec(ctx context.Context, req Request) Decision {
	act, err := action.OfExec(req.Tool, req.Input)
	if err != nil {
		return closed("the action's input could not be read: " + err.Error())
	}
	if r := act.Refused; r != nil {
		req.Note = "pao could not resolve the command, so no grant can admit it: " + r.Error()
		return withNote(g.ask(ctx, req, act.Input, nil), req.Note)
	}
	if g.Grants == nil {
		return closed("no command grants are configured")
	}
	o := g.Grants.Scope(req.Tool, act.Commands)
	if o.Effect == action.Denied {
		return Decision{Via: "grant", Reason: o.Reason.Error()}
	}
	remember := func() error { return g.Policy.RememberCommands(req.Tool, act.Commands) }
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
	if remember != nil && g.Policy.AdmitsCommands(req.Tool, act.Commands) {
		return Decision{Allow: true, Via: "rule", Reason: "allowed by policy"}
	}
	if o.Effect != action.Admitted {
		req.Note = "the grant does not admit it: " + o.Reason.Error() + caveat
		return withNote(g.ask(ctx, req, act.Input, remember), req.Note)
	}
	if g.Standing != nil {
		switch c, why := g.Standing.Covers(ctx, req.Agent, req.Tool); c {
		case Covered:
			return Decision{Allow: true, Via: "standing", Reason: orDefault(why, "in the scope of the task it runs")}
		case Refused:
			return Decision{Via: "standing", Reason: orDefault(why, "its task's standing authorization no longer holds")}
		}
	}
	return g.escalate(ctx, req, act.Input, remember)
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
func (g *Gate) ask(ctx context.Context, req Request, canon string, remember func() error) Decision {
	if g.Asker == nil {
		return closed("no operator is configured to approve this action")
	}
	timeout := g.AskTimeout
	if timeout <= 0 {
		timeout = 5 * time.Minute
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
	if !ans.Allow {
		return Decision{Via: "operator", Reason: orDefault(ans.Reason, "denied by the operator")}
	}
	if ans.Remember && remember == nil {
		return Decision{Allow: true, Via: "operator", Reason: "approved by the operator for this once: no rule can allow it unasked"}
	}
	if ans.Remember {
		if err := remember(); err != nil {
			// The action is approved for this once; only the write-back failed.
			return Decision{Allow: true, Via: "operator", Reason: "approved by the operator (not remembered: " + err.Error() + ")"}
		}
	}
	return Decision{Allow: true, Via: "operator", Reason: "approved by the operator"}
}

// Denied reports whether a deny rule refuses the action, and why. It is the
// whole of the gate for the operator's own act: the operator is never asked,
// but a deny binds them as it binds an agent (ADR-0062 point 5). An input that
// cannot be read is refused, as Decide refuses it.
func (g *Gate) Denied(tool string, input json.RawMessage) (string, bool) {
	canon, err := action.Canonical(input)
	if err != nil {
		return "the action's input could not be read: " + err.Error(), true
	}
	if _, denied := g.Policy.Denies(tool, canon); denied {
		return "denied by policy", true
	}
	// An exec tool's grant refuses what its not-allowed set names, the
	// operator's own call included (ADR-0063 point 6).
	if _, exec := action.ExecTag(tool); exec && g.Grants != nil {
		if act, err := action.OfExec(tool, input); err == nil && act.Refused == nil {
			if o := g.Grants.Scope(tool, act.Commands); o.Effect == action.Denied {
				return o.Reason.Error(), true
			}
		}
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
