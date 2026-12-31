package task

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/metrics"
)

const agentsBusy = "every agent that could run it holds another task"

// WaitKind is the kind of reason an open task waits for: the reason itself is
// free text, and names tasks, accounts and folders, so metrics count its kind
// (ADR-0156).
type WaitKind string

// The kinds of wait.
const (
	// WaitAcceptance waits for the operator to accept an agent-made task.
	WaitAcceptance WaitKind = "acceptance"
	// WaitTriggerTurn waits for an earlier task of its trigger.
	WaitTriggerTurn WaitKind = "trigger_turn"
	// WaitUndefinedTag carries a tag the node no longer defines.
	WaitUndefinedTag WaitKind = "undefined_tag"
	// WaitLaunch cannot be launched as it stands (its profile or checkout).
	WaitLaunch WaitKind = "launch"
	// WaitAgentsBusy has agents that could run it, all holding other tasks.
	WaitAgentsBusy WaitKind = "agents_busy"
	// WaitNoAgent has no agent that could run it, and no one-off to start.
	WaitNoAgent WaitKind = "no_agent"
	// WaitBudget is held back by an account's budget.
	WaitBudget WaitKind = "budget"
	// WaitOneOffUnavailable waits for something its one-off needs, such as a
	// folder another agent holds read-write.
	WaitOneOffUnavailable WaitKind = "oneoff_unavailable"
	// WaitOneOffRetry waits to retry a one-off that failed to start.
	WaitOneOffRetry WaitKind = "oneoff_retry"
	// WaitParked waits for a parked task of its trigger to free a folder.
	WaitParked WaitKind = "parked"
	// WaitOther is a wait recorded without a kind.
	WaitOther WaitKind = "other"
)

// WaitKinds are every kind of wait.
var WaitKinds = []WaitKind{WaitAcceptance, WaitTriggerTurn, WaitUndefinedTag, WaitLaunch, WaitAgentsBusy,
	WaitNoAgent, WaitBudget, WaitOneOffUnavailable, WaitOneOffRetry, WaitParked, WaitOther}

// The outcomes of dispatch the metrics count (ADR-0156).
const (
	// DispatchAssigned is a task handed to an agent that carries its tags.
	DispatchAssigned = "assigned"
	// DispatchOneOff is a task handed to a one-off started for it.
	DispatchOneOff = "oneoff_started"
	// DispatchOneOffFailed is a one-off that could not be started.
	DispatchOneOffFailed = "oneoff_failed"
)

// The counters whose labels are this package's fixed sets start with every
// label value at zero, so the first event after pao starts is an increase.
func init() {
	metrics.DispatchOutcomes.Seed(DispatchAssigned, DispatchOneOff, DispatchOneOffFailed)
	for _, k := range WaitKinds {
		metrics.DispatchWaits.Seed(string(k))
	}
	for _, s := range Statuses {
		metrics.TaskTransitions.Seed(string(s))
	}
}

// pickWait is the kind of the reason pick, or the one-off selection after it,
// gave for finding no agent.
func pickWait(why string) WaitKind {
	switch {
	case why == agentsBusy:
		return WaitAgentsBusy
	case strings.HasPrefix(why, "held: "), strings.Contains(why, "budget headroom"):
		return WaitBudget
	}
	return WaitNoAgent
}

// WaitingKind is the kind of reason t waits for, and whether it waits: an open
// task with no assignee that dispatch has noted a reason for.
func (t Task) WaitingKind() (WaitKind, bool) {
	if t.DispatchWait == nil || t.Status != Open || t.Assignee != "" {
		return "", false
	}
	if t.DispatchWait.Kind == "" {
		return WaitOther, true
	}
	return t.DispatchWait.Kind, true
}

// Keep the episode across restarts and log truncation. Assignment ends it.
type dispatchWait struct {
	Reason string
	// Kind is the reason's kind, a bounded label for metrics (ADR-0156).
	// A wait kept from before kinds were recorded has none.
	Kind   WaitKind `yaml:"kind,omitempty"`
	Since  time.Time
	Holder string
	Busy   bool
	Warned bool
}

func (d *Dispatcher) warnWaiting(ctx context.Context, open []Task, active map[string]bool) {
	if d.Svc.Notify == nil {
		return
	}
	now := d.Svc.now()
	type key struct{ owner, reason string }
	groups := map[key][]Task{}
	for _, t := range open {
		w := t.DispatchWait
		if w == nil || w.Warned || w.Busy || active[w.Holder] || now.Sub(w.Since) <= d.WaitWarnAfter {
			continue
		}
		if d.markWarned(t) {
			k := key{t.Owner, w.Reason}
			groups[k] = append(groups[k], t)
		}
	}
	for k, tasks := range groups {
		var lines []string
		for _, t := range tasks {
			lines = append(lines, fmt.Sprintf("%s has waited %s", head(t), now.Sub(t.DispatchWait.Since).Truncate(time.Second)))
		}
		d.Svc.notify(ctx, tasks[0], Pao, core.NoticeTaskWaiting, strings.Join(lines, "; ")+": "+k.reason)
	}
}

// Recheck the pass snapshot under the service lock before claiming a notice.
func (d *Dispatcher) markWarned(before Task) bool {
	s := d.Svc
	s.mu.Lock()
	defer s.mu.Unlock()
	t, folder, err := s.Store.Get(before.ID)
	if err != nil || t.Status != Open || t.Assignee != "" || t.DispatchWait == nil || *t.DispatchWait != *before.DispatchWait {
		return false
	}
	t.DispatchWait.Warned = true
	if err := s.Store.Put(folder, t); err != nil {
		slog.Warn("dispatch: could not record wait warning", "task", t.ID, "error", err)
		return false
	}
	return true
}
