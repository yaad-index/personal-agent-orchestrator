package gate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

func bytesReader(b []byte) io.Reader { return bytes.NewReader(b) }

// Request is one action an agent is about to take.
type Request struct {
	Agent string `json:"agent"`
	Tool  string `json:"tool"`
	// Input is the tool's arguments as the backend gave them (JSON).
	Input json.RawMessage `json:"input"`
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

// Gate decides actions. Judge may be nil (no judge configured): an uncovered
// action then goes straight to the operator.
type Gate struct {
	Policy *Policy
	// Standing, when set, is consulted after the deny rules and before
	// anything else: a covered call runs unasked, a refused one is denied.
	// Nil leaves every call to the rules, the judge and the operator.
	Standing Standing
	Judge    Judge
	Asker    Asker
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
	canon, err := canonical(req.Input)
	if err != nil {
		return closed("the action's input could not be read: " + err.Error())
	}

	if _, denied := g.Policy.Denies(req.Tool, canon); denied {
		return Decision{Via: "rule", Reason: "denied by policy"}
	}
	// An ask rule puts the action to the operator ahead of everything that
	// would let it run unasked, a task's standing authorization included.
	if _, ask := g.Policy.Asks(req.Tool, canon); ask {
		return g.ask(ctx, req, canon, false)
	}
	if g.Standing != nil {
		switch c, why := g.Standing.Covers(ctx, req.Agent, req.Tool); c {
		case Covered:
			return Decision{Allow: true, Via: "standing", Reason: orDefault(why, "in the scope of the task it runs")}
		case Refused:
			return Decision{Via: "standing", Reason: orDefault(why, "its task's standing authorization no longer holds")}
		}
	}
	if rule, ok := g.Policy.Lookup(req.Tool, canon); ok {
		switch {
		case rule.Effect == EffectAllow:
			return Decision{Allow: true, Via: "rule", Reason: "allowed by policy"}
		case g.AutoAllow[rule.Risk]:
			return Decision{Allow: true, Via: "rule", Reason: fmt.Sprintf("%s actions are allowed", rule.Risk)}
		}
		// A known but higher-risk action asks the operator directly: the policy
		// has already classified it, so there is nothing fuzzy for a judge.
		return g.ask(ctx, req, canon, true)
	}

	// Uncovered: a judge first, if there is one.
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
	return g.ask(ctx, req, canon, true)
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

// ask puts the action to the operator. remember says whether an "always"
// answer is written back: not for an action an ask rule matched, since the ask
// rule comes before any allow and would ask again, so an allow written back
// would only look like it holds.
func (g *Gate) ask(ctx context.Context, req Request, canon string, remember bool) Decision {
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
	if ans.Remember && !remember {
		return Decision{Allow: true, Via: "operator", Reason: "approved by the operator for this once: a rule asks about it every time"}
	}
	if ans.Remember {
		if err := g.Policy.Remember(req.Tool, canon); err != nil {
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
	canon, err := canonical(input)
	if err != nil {
		return "the action's input could not be read: " + err.Error(), true
	}
	if _, denied := g.Policy.Denies(tool, canon); denied {
		return "denied by policy", true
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

// canonical re-encodes JSON with sorted keys and no insignificant whitespace,
// so a rule matches the same action however the backend ordered its arguments.
func canonical(raw json.RawMessage) (string, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return "{}", nil
	}
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber() // keep numbers exactly as written; float64 would reshape them
	if err := dec.Decode(&v); err != nil {
		return "", err
	}
	if dec.More() {
		return "", errors.New("trailing data after the input")
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
