package task

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// The names the gate judges a promotion by (ADR-0115 point 3). Promoting a
// draft the operator owns, by an agent, is an action of its own, so it is held
// at the level of creating the operator's task, never at that of promoting
// one's own.
const (
	ActionPromote            = "pao.promote_task"
	ActionPromoteForOperator = "pao.promote_operator_task"
)

// status is the status a task made from n starts in.
func (n New) status() Status {
	if n.Draft {
		return Draft
	}
	return Open
}

// title is the title a task made from n carries: its own, or, for a draft
// that has none, the first line of its description, cut to MaxTitle.
func (n New) title() string {
	if !n.Draft || strings.TrimSpace(n.Title) != "" {
		return n.Title
	}
	line, _, _ := strings.Cut(strings.TrimSpace(n.Description), "\n")
	line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
	if len(line) > MaxTitle {
		line = line[:MaxTitle]
		for !utf8.ValidString(line) {
			line = line[:len(line)-1]
		}
	}
	return line
}

// Promote turns a draft into an open task that enters dispatch as one created
// live does (ADR-0115 point 3). Who may promote it is who may cancel it. It is
// checked as a live task is at creation, its owner's tags read afresh; one that
// does not pass stays a draft, and the reason is given. An agent promotes a
// draft the operator owns only with PromoteForOperator. One promoted by other
// than its owner starts with standing authorization off until its owner
// accepts it. Its owner is told.
func (s *Service) Promote(ctx context.Context, who access.Subject, id string) (Task, error) {
	return s.promoteAs(ctx, who, id, ActionPromote)
}

// PromoteForOperator is an agent carrying a task-admin tag promoting a draft
// the operator owns, judged by the gate under its own action, at the level of
// creating the operator's task (ADR-0115 point 3, ADR-0073). It promotes no
// other draft.
func (s *Service) PromoteForOperator(ctx context.Context, who access.Subject, id string) (Task, error) {
	return s.promoteAs(ctx, who, id, ActionPromoteForOperator)
}

func (s *Service) promoteAs(ctx context.Context, who access.Subject, id, action string) (Task, error) {
	t, err := s.promote(ctx, who, id, action)
	if err != nil {
		return Task{}, err
	}
	s.notify(ctx, t, who.String(), core.NoticeTaskStatus, fmt.Sprintf("%s: promoted from a draft by %s, to be dispatched.", head(t), who.String()))
	return t, nil
}

func (s *Service) promote(ctx context.Context, who access.Subject, id, action string) (Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, err := s.open(who, id, "promotes")
	if err != nil {
		return Task{}, err
	}
	if t.Status != Draft {
		return Task{}, fmt.Errorf("%w: task %s is %s, not a draft", ErrBadRequest, t.ID, t.Status)
	}
	forOperator := t.Owner == access.Operator.String() && who.Kind != access.KindOperator
	switch {
	case forOperator && action != ActionPromoteForOperator:
		return Task{}, fmt.Errorf("%w: a draft the operator owns is promoted by an agent only with promote_operator_task", ErrDenied)
	case !forOperator && action == ActionPromoteForOperator:
		return Task{}, fmt.Errorf("%w: promote_operator_task promotes only a draft the operator owns, by an agent; use promote_task", ErrBadRequest)
	}
	next := t
	next.Status = Open
	if err := s.promotable(who, next); err != nil {
		return Task{}, fmt.Errorf("task %s stays a draft: %w", t.ID, err)
	}
	// Whoever answers the gate sees the whole of the task about to go live,
	// and whose it is.
	d, err := s.decide(ctx, who, action, map[string]any{
		"id": t.ID, "owner": t.Owner, "title": t.Title, "description": t.Description, "done": t.Done, "how": t.How,
		"profile": t.Profile, "tags": t.Tags, "parent": t.Parent, "tools": t.Attachments.Tools, "scripts": t.Attachments.Scripts, "secret": t.Attachments.Secret,
		"still_ask": t.StillAsk, "priority": t.Priority,
	})
	if err != nil {
		return Task{}, err
	}
	next.add(LogEntry{At: s.now(), By: who.String(), Kind: EntryStatus, Status: Open, Text: "promoted from a draft"})
	s.taint(&next, who, "promoted")
	if next.Unaccepted && next.Owner == access.Operator.String() && !next.AwaitsAcceptance && who.Kind != access.KindOperator && !OperatorAnswered(d) {
		// Promoted by an agent that a rule or mode let through, no one read
		// it: its first run waits for the operator to accept it (ADR-0073
		// point 5).
		next.AwaitsAcceptance = true
		next.add(LogEntry{At: s.now(), By: Pao, Kind: EntryLog, Text: "not accepted: it is not dispatched until the operator accepts the task as it stands, or rejects it"})
	}
	if err := s.Store.Put(FolderOpen, next); err != nil {
		return Task{}, err
	}
	s.changed()
	return next, nil
}

// promotable checks t, a draft about to be open, as a live task is checked at
// creation (ADR-0115 point 3): whole, its secret fitting its tags, every tag
// held by its owner now (ADR-0060 point 3), none a task-admin tag, and a
// priority exempt from the budget only where the operator promotes it
// (ADR-0113 point 4).
func (s *Service) promotable(who access.Subject, t Task) error {
	if err := s.ValidateSubmission(t); err != nil {
		return fmt.Errorf("%w: %v", ErrBadRequest, err)
	}
	if err := s.checkDefined(t.Tags); err != nil {
		return err
	}
	if err := s.secretFits(t); err != nil {
		return err
	}
	if err := s.ownerHolds(t); err != nil {
		return err
	}
	if ps := s.priorities(); ps.Of(t) != ps.Default {
		return s.mayCarry(who, ps.Of(t), t.Unaccepted)
	}
	return nil
}

// ownerHolds checks that t's owner holds every tag t carries now, read afresh
// (ADR-0060 point 3), and that none is a task-admin tag (ADR-0071 point 5).
func (s *Service) ownerHolds(t Task) error {
	owner, err := access.ParseSubject(t.Owner)
	if err != nil {
		return fmt.Errorf("%w: its owner %q is not a subject", ErrBadRequest, t.Owner)
	}
	if tag, ok := s.unheld(owner, t.Tags); ok {
		return fmt.Errorf("%w: its owner %s does not hold tag %q", ErrBadRequest, t.Owner, tag)
	}
	if tag, ok := s.AdminTag(t.Tags); ok {
		return fmt.Errorf("%w: tag %q gives the operator's view of tasks, which a task may not carry", ErrBadRequest, tag)
	}
	return nil
}
