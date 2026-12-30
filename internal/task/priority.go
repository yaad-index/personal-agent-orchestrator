package task

import (
	"context"
	"fmt"
	"slices"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// FieldPriority names a change of a task's priority in its log: an edit
// entry whose text is the priority it had before.
const FieldPriority = "priority"

// Priorities are the priorities a task may carry, highest first, which of them
// the budget gate does not hold back, and the one a task takes when its
// creator names none (ADR-0113). The values are the operator's labels: nothing
// here knows any one of them.
type Priorities struct {
	Order   []string
	Exempt  []string
	Default string
}

// DefaultPriorities are the priorities a node has when its config sets none.
var DefaultPriorities = Priorities{Order: []string{"high", "normal", "low"}, Exempt: []string{"high"}, Default: "normal"}

// Valid reports whether p is one of the priorities.
func (p Priorities) Valid(v string) bool { return slices.Contains(p.Order, v) }

// IsExempt reports whether v is a priority the budget gate does not hold back.
func (p Priorities) IsExempt(v string) bool { return slices.Contains(p.Exempt, v) }

// Of is t's priority: its own, or the default for a task made before it
// carried one, or carrying one the config no longer has.
func (p Priorities) Of(t Task) string {
	if p.Valid(t.Priority) {
		return t.Priority
	}
	return p.Default
}

// Rank orders a priority: 0 for the highest. One not in the set ranks as the
// default.
func (p Priorities) Rank(v string) int {
	if i := slices.Index(p.Order, v); i >= 0 {
		return i
	}
	return slices.Index(p.Order, p.Default)
}

// priorities is the service's set, the default where none is given.
func (s *Service) priorities() Priorities {
	if s.Priorities == nil {
		return DefaultPriorities
	}
	if p := s.Priorities(); len(p.Order) > 0 {
		return p
	}
	return DefaultPriorities
}

// mayCarry checks that who may give a task priority v: one of the set, and
// an exempt one only by the operator (ADR-0113 point 4), and not on a task an
// unaccepted trigger fired. An exempt priority is leave to spend past the
// budget, which 0108 kept the operator's alone.
func (s *Service) mayCarry(who access.Subject, v string, unaccepted bool) error {
	ps := s.priorities()
	if !ps.Valid(v) {
		return fmt.Errorf("%w: priority %q is not one of %v", ErrBadRequest, v, ps.Order)
	}
	if ps.IsExempt(v) && (who.Kind != access.KindOperator || unaccepted) {
		return fmt.Errorf("%w: priority %q is exempt from the budget, which only the operator gives a task", ErrDenied, v)
	}
	return nil
}

// MayCarry checks that who may give a task priority v, as a trigger's
// definition gives one to each task it fires: one of the node's priorities,
// and one exempt from the budget only where who is the operator.
func (s *Service) MayCarry(who access.Subject, v string) error { return s.mayCarry(who, v, false) }

// SetPriority changes a task's priority, waiting or worked, from its next
// dispatch decision on; a run under way goes on (ADR-0113 point 5). Who may
// change it is who may edit it, and a priority exempt from the budget is the
// operator's alone to give. The earlier priority is kept in the log.
func (s *Service) SetPriority(ctx context.Context, who access.Subject, id, priority string) (Task, error) {
	s.mu.Lock()
	t, err := s.open(who, id, "changes the priority of")
	if err != nil {
		s.mu.Unlock()
		return Task{}, err
	}
	if err := s.mayCarry(who, priority, t.Unaccepted); err != nil {
		s.mu.Unlock()
		return Task{}, err
	}
	was := s.priorities().Of(t)
	if was == priority {
		s.mu.Unlock()
		return t, nil
	}
	if err := s.approve(ctx, who, ActionEdit, map[string]any{"id": id, "title": t.Title, "owner": t.Owner, "changes": map[string]string{"priority": priority}}); err != nil {
		s.mu.Unlock()
		return Task{}, err
	}
	t.Priority = priority
	t.add(LogEntry{At: s.now(), By: who.String(), Kind: EntryEdit, Field: FieldPriority, Text: was})
	if err := s.Store.Put(FolderOpen, t); err != nil {
		s.mu.Unlock()
		return Task{}, err
	}
	s.mu.Unlock()
	s.changed()
	s.notify(ctx, t, who.String(), core.NoticeTaskEdited, fmt.Sprintf("%s: %s changed its priority from %s to %s.", head(t), who, was, priority))
	return t, nil
}
