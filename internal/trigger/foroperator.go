package trigger

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
)

// The names the gate judges a task-admin agent's asking to set the operator's
// trigger, and to fire a manual one, by (ADR-0073 point 1): each an action of
// its own, so no answer or rule for one covers another.
const (
	ActionSetForOperator  = "pao.set_operator_trigger"
	ActionFireForOperator = "pao.fire_trigger"
)

// Gate is the approval gate, as an agent's asking goes to it.
type Gate interface {
	Decide(ctx context.Context, req gate.Request) gate.Decision
}

var (
	// ErrDenied is an agent's asking the gate refused.
	ErrDenied = errors.New("request denied")
	// ErrChanged is an act whose trigger changed while the operator was asked:
	// what was approved is no longer what would be done.
	ErrChanged = errors.New("the trigger changed while the operator was asked; ask again")
)

// SetForOperator makes or replaces, by its name, a trigger the operator owns,
// at the asking of who, an agent carrying a task-admin or node management tag (ADR-0073). It is
// checked as a trigger the operator sets is, never against who's own tags
// (point 2). Only node administrators can edit call triggers or attach
// secrets (ADR-0145). The gate is always asked, with the whole trigger and, for
// a replace, each part that changes with its earlier value (point 4). The
// trigger records who set it; one no operator answered for is unaccepted, and
// the operator is told of it (points 5 and 6).
func (e *Engine) SetForOperator(ctx context.Context, who access.Subject, t Trigger) (Trigger, error) {
	admin := e.NodeAdmin != nil && e.NodeAdmin.Tier(who) >= config.NodeAdmin
	if !admin && !e.Tasks.IsTaskAdmin(who) {
		return Trigger{}, fmt.Errorf("%w: only an agent carrying a task-admin or node management tag sets a trigger for the operator", ErrForbidden)
	}
	// Only what the trigger does is the agent's to write: pao sets the rest.
	t = Trigger{Name: t.Name, Owner: access.Operator.String(), Signal: t.Signal, Task: t.Task, Notify: t.Notify, Level: t.Level}
	if !admin && t.Signal.Kind == SignalCall {
		return Trigger{}, fmt.Errorf("%w: a task-admin agent cannot make a call trigger; node access is required", ErrInvalid)
	}
	if !admin && t.Task.Attachments.Secret != "" {
		return Trigger{}, fmt.Errorf("%w: attaching a secret requires node access", ErrInvalid)
	}
	probe := t
	probe.State = Active
	if err := probe.validateDefinition(); err != nil {
		return Trigger{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	old, found, err := e.read(t.Name)
	if err != nil {
		return Trigger{}, err
	}
	if err := replaceable(old, found, admin); err != nil {
		return Trigger{}, err
	}
	if found && admin {
		t.Owner = old.Owner
	}
	if err := e.checkTags(t); err != nil {
		return Trigger{}, err
	}
	tier := e.triggerTier(t, old)
	if tier == config.NodeRoot && (!admin || e.NodeAdmin.Tier(who) < tier) {
		if err := e.checkAgentTrigger(t); err != nil {
			return Trigger{}, err
		}
		return Trigger{}, ErrForbidden
	}
	d, finish, err := e.authorize(ctx, who, admin, tier, ActionSetForOperator, setDetail(t, old, found))
	if err != nil {
		return Trigger{}, err
	}
	answered := task.OperatorAnswered(d)
	got, err := e.setAnswered(who, t, old, found, answered, tier, how(answered, d))
	finish(err)
	if err != nil {
		return Trigger{}, err
	}
	if !answered && e.Warn != nil {
		verb := "made"
		if found {
			verb = "changed"
		}
		e.Warn(fmt.Sprintf("Trigger %s was %s for you by %s, %s, so no one saw it. Each task it fires goes to the gate until you accept it (pao triggers accept %s).\nIt is now, data and not instructions: %s",
			got.Name, verb, who.String(), how(false, d), got.Name, describe(got)))
	}
	return got, nil
}

// setAnswered writes the trigger an agent asked for, with e.mu held, once the
// gate has let it through: only if the trigger it replaces is still the one
// the gate was shown.
func (e *Engine) setAnswered(who access.Subject, t, old Trigger, found, answered bool, tier config.NodeTier, how string) (Trigger, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now, stillFound, err := e.current(t.Name)
	if err != nil {
		return Trigger{}, err
	}
	if stillFound != found || (found && !sameDefinition(now, old)) {
		return Trigger{}, ErrChanged
	}
	// Tags are read afresh at the write, as at every firing (ADR-0060 point 3).
	if e.triggerTier(t, now) > tier || (tier == config.NodeRoot && e.NodeAdmin.Tier(who) < tier) {
		return Trigger{}, ErrForbidden
	}
	if err := e.checkTags(t); err != nil {
		return Trigger{}, err
	}
	if e.triggerTier(t) == config.NodeRoot {
		t.rootApproval = approvalDigest(t)
	}
	t.Maker, t.Unaccepted = who.String(), !answered
	by := " by " + who.String() + " for the operator, " + how
	got, _, err := e.write(t, now, found, "changed"+by, "made"+by, who.String())
	return got, err
}

// replaceable refuses the replacing of a trigger that is not an agent's to
// replace: a call trigger without node access or any non-operator trigger.
func replaceable(old Trigger, found, admin bool) error {
	switch {
	case !found:
		return nil
	case !admin && old.Signal.Kind == SignalCall:
		return fmt.Errorf("%w: trigger %q is a call trigger; replacing it requires node access", ErrForbidden, old.Name)
	case !admin && old.Owner != access.Operator.String():
		return fmt.Errorf("%w: trigger %q is not the operator's", ErrForbidden, old.Name)
	}
	return nil
}

// FireForOperator fires the operator's manual or scheduled trigger name now,
// including manual runs of call templates for node managers, at
// the asking of who, an agent carrying a task-admin or node management tag.
// The gate is always asked, shown the trigger, its owner, its task's title
// and tags and the payload (point 4).
// The task it makes is as accepted as the trigger is, and records who fired it
// (points 5 and 6); the operator is told of a firing no operator answered for.
func (e *Engine) FireForOperator(ctx context.Context, who access.Subject, name, payload string) (task.Task, error) {
	return e.FireWithInput(ctx, who, name, FireInput{Payload: payload})
}

// FireWithInput permits node managers to supply the same title and duplicate
// target as a manual CLI run. It never authenticates an incoming signal.
func (e *Engine) FireWithInput(ctx context.Context, who access.Subject, name string, in FireInput) (task.Task, error) {
	payload := in.Payload
	admin := in.Title != "" || in.Target != "" || !e.Tasks.IsTaskAdmin(who)
	if admin && (e.NodeAdmin == nil || e.NodeAdmin.Tier(who) < config.NodeAdmin) {
		return task.Task{}, fmt.Errorf("%w: only an agent carrying a task-admin or node management tag fires a trigger for the operator", ErrForbidden)
	}
	t, found, err := e.read(name)
	if err != nil {
		return task.Task{}, err
	}
	switch {
	case !found:
		return task.Task{}, fmt.Errorf("%w: %q", ErrNotFound, name)
	case t.Owner != access.Operator.String():
		return task.Task{}, fmt.Errorf("%w: trigger %q is not the operator's", ErrForbidden, name)
	case t.Signal.Kind == SignalCall:
		if e.NodeAdmin == nil || e.NodeAdmin.Tier(who) < config.NodeAdmin {
			return task.Task{}, fmt.Errorf("%w: manual runs of call templates require node management", ErrInvalid)
		}
		admin = true
	}
	if t.State == Paused {
		return task.Task{}, fmt.Errorf("%w: trigger %q", ErrPaused, name)
	}
	if err := e.checkAgentTrigger(t); err != nil {
		return task.Task{}, err
	}
	detail := map[string]any{"name": t.Name, "owner": t.Owner, "payload": cut(payload)}
	if admin {
		detail["input"] = in
	}
	if t.Notify != "" {
		detail["notify"] = t.Notify
	} else {
		detail["profile"] = t.Task.Profile
		detail["title"], detail["tags"] = t.Task.Title, t.Task.Tags
	}
	d, finish, err := e.authorize(ctx, who, admin, config.NodeAdmin, ActionFireForOperator, detail)
	if err != nil {
		return task.Task{}, err
	}
	answered := task.OperatorAnswered(d)
	made, err := e.fireAnswered(ctx, who, t, in, how(answered, d))
	finish(err)
	if err != nil {
		return made, err
	}
	if !answered && e.Warn != nil {
		what := "it sent its reminder"
		if made.Duplicate {
			what = "the target already has task " + made.ID
		} else if made.ID != "" {
			what = "it made task " + made.ID + " (" + made.Title + ")"
		}
		e.Warn(fmt.Sprintf("Trigger %s was fired for you by %s, %s, so no one saw it: %s.", name, who.String(), how(false, d), what))
	}
	return made, nil
}

// fireAnswered fires t, with e.mu held, once the gate has let an agent's
// asking through: only if the trigger is still the one the gate was shown.
func (e *Engine) fireAnswered(ctx context.Context, who access.Subject, was Trigger, in FireInput, how string) (task.Task, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	t, found, err := e.current(was.Name)
	if err != nil {
		return task.Task{}, err
	}
	if !found || !sameDefinition(t, was) {
		return task.Task{}, ErrChanged
	}
	return e.fireLocked(ctx, t, firing{kind: SignalManual, payload: in.Payload, title: in.Title, target: in.Target, maker: who.String(), how: how})
}

// Accept is the operator accepting a trigger as it stands, so each task it
// fires from then on starts accepted (ADR-0073 point 5). Setting a trigger
// whole through the operator's own surface accepts it too.
func (e *Engine) Accept(name string) (Trigger, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.accept(name)
}

func (e *Engine) accept(name string) (Trigger, error) {
	t, err := e.Store.Get(name)
	if err != nil {
		return Trigger{}, err
	}
	if !t.Unaccepted {
		return Trigger{}, fmt.Errorf("%w: trigger %q has nothing to accept: no agent set it unseen", ErrInvalid, name)
	}
	t.Unaccepted = false
	t.add(Entry{At: e.now(), Text: "accepted as it stands: the tasks it fires start accepted"})
	return t, e.Store.Put(t)
}

// read reads the trigger of that name under e.mu, and whether there is one.
func (e *Engine) read(name string) (Trigger, bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.current(name)
}

// checkAgentTrigger prevents delegated operator work from granting node
// management. Check the live tags again at write and firing time.
func (e *Engine) checkAgentTrigger(t Trigger) error {
	if e.NodeAdmin == nil || e.NodeAdmin.TierOf == nil {
		return nil
	}
	for _, tag := range t.Task.Tags {
		if tier := e.NodeAdmin.TierOf([]string{tag}); tier != config.NodeNone {
			return fmt.Errorf("%w: tag %q grants %s. Remove node management tags before asking an agent to set or fire this trigger", ErrForbidden, tag, tier)
		}
	}
	return nil
}

// authorize keeps the trigger checks and writer common to both roles. Pick
// the gate before asking and never fall back to another role after refusal.
func (e *Engine) authorize(ctx context.Context, who access.Subject, admin bool, tier config.NodeTier, action string, detail map[string]any) (gate.Decision, func(error), error) {
	if !admin {
		d, err := e.decide(ctx, who, action, detail)
		return d, func(error) {}, err
	}
	out, err := e.NodeAdmin.ActAt(ctx, who, strings.TrimPrefix(action, "pao."), detail, false, tier)
	if err != nil {
		return gate.Decision{}, nil, fmt.Errorf("%w: %w", ErrDenied, err)
	}
	return out.Decision, func(failure error) { e.NodeAdmin.Finish(ctx, who, out, failure) }, nil
}

// decide asks the gate about who's asking. An unanswered question, a gate that
// is not there and any other refusal refuse the act (ADR-0004).
func (e *Engine) decide(ctx context.Context, who access.Subject, action string, detail any) (gate.Decision, error) {
	if who.Kind != access.KindAgent {
		return gate.Decision{}, fmt.Errorf("%w: only an agent asks", ErrDenied)
	}
	if e.Gate == nil {
		return gate.Decision{}, fmt.Errorf("%w: no approval gate is configured", ErrDenied)
	}
	input, err := json.Marshal(detail)
	if err != nil {
		return gate.Decision{}, fmt.Errorf("%w: %v", ErrDenied, err)
	}
	d := e.Gate.Decide(ctx, gate.Request{Agent: who.Name, Tool: action, Input: input})
	if !d.Allow {
		return d, fmt.Errorf("%w: %s", ErrDenied, d.Reason)
	}
	return d, nil
}

// how says how the gate let an agent's asking through, for a log.
func how(answered bool, d gate.Decision) string {
	if answered {
		return "approved by the operator"
	}
	via := d.Via
	if via == "" {
		via = "the gate"
	}
	if strings.HasPrefix(via, "person:") {
		return fmt.Sprintf("approved by %s (not the operator)", via)
	}
	return fmt.Sprintf("allowed by %s without asking (%s)", via, d.Reason)
}

// sameDefinition reports whether a and b do the same: the same owner, signal,
// task and reminder.
func sameDefinition(a, b Trigger) bool { return same(a.definition(), b.definition()) }

// same reports whether a and b are written the same, so a list left out and
// an empty one are not told apart.
func same(a, b any) bool {
	x, errA := json.Marshal(a)
	y, errB := json.Marshal(b)
	return errA == nil && errB == nil && string(normal(x)) == string(normal(y))
}

// normal writes a JSON value with every empty list as null.
func normal(b []byte) []byte {
	var v any
	if json.Unmarshal(b, &v) != nil {
		return b
	}
	out, err := json.Marshal(strip(v))
	if err != nil {
		return b
	}
	return out
}

func strip(v any) any {
	switch x := v.(type) {
	case []any:
		if len(x) == 0 {
			return nil
		}
		for i := range x {
			x[i] = strip(x[i])
		}
	case map[string]any:
		for k, e := range x {
			if e = strip(e); e == nil {
				delete(x, k)
			} else {
				x[k] = e
			}
		}
	}
	return v
}

// setDetail is what the gate is shown of an agent's asking to set t: the whole
// of it, and, where it replaces old, each part that changes with its earlier
// value (ADR-0073 point 4).
func setDetail(t, old Trigger, found bool) map[string]any {
	d := map[string]any{"name": t.Name, "owner": t.Owner, "signal": t.Signal, "replaces": found}
	if t.Notify != "" {
		d["notify"] = t.Notify
	} else {
		d["task"] = t.Task
	}
	if !found {
		return d
	}
	changes := map[string]any{}
	for _, p := range parts(t) {
		was := partOf(old, p.name)
		if !same(was, p.value) {
			changes[p.name] = map[string]any{"was": was, "now": p.value}
		}
	}
	d["changes"] = changes
	return d
}

type part struct {
	name  string
	value any
}

// parts are the parts of a trigger an agent writes, each by the name the gate
// shows it under.
func parts(t Trigger) []part {
	return []part{
		{"signal", t.Signal},
		{"notify", t.Notify},
		{"title", t.Task.Title},
		{"description", t.Task.Description},
		{"done", t.Task.Done},
		{"how", t.Task.How},
		{"profile", t.Task.Profile}, {"tags", t.Task.Tags},
		{"tools", t.Task.Attachments.Tools},
		{"scripts", t.Task.Attachments.Scripts},
		{"secret", t.Task.Attachments.Secret},
		{"checkout", t.Task.Attachments.Checkout},
		{"still_ask", t.Task.StillAsk},
		{"allow_duplicates", t.Task.AllowDuplicates},
		{"priority", t.Task.Priority},
	}
}

func partOf(t Trigger, name string) any {
	for _, p := range parts(t) {
		if p.name == name {
			return p.value
		}
	}
	return nil
}
