package task

import (
	"context"
	"fmt"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
)

// ActionCreateForOperator is the name the gate judges a task-admin agent's
// asking to create a task the operator owns by (ADR-0073 point 1): an action
// of its own, apart from an agent creating its own task, so no answer or rule
// for one covers the other.
const ActionCreateForOperator = "pao.create_operator_task"

// OperatorAnswered reports whether the operator answered the gate's question
// for an act, and so read the whole of it: only then does what the act made
// start accepted (ADR-0073 point 5). An act a rule, a judge or anything else
// allowed was seen by no one.
func OperatorAnswered(d gate.Decision) bool { return d.Allow && d.Via == "operator" }

// IsTaskAdmin reports whether who is an agent carrying a task-admin tag now,
// read afresh (ADR-0071 point 1): the agent that may ask to make the
// operator's tasks and triggers (ADR-0073 point 1).
func (s *Service) IsTaskAdmin(who access.Subject) bool { return s.admin(who) }

// CreateForOperator makes an open task the operator owns, or a draft where n
// asks for one (ADR-0115), at the asking of who, an agent carrying a
// task-admin tag (ADR-0073). It is checked as a task the operator makes is,
// never against who's own tags: the operator must hold each
// tag, it may not carry a task-admin tag, and a parent must be a task in who's
// view (point 2). It carries no secret (point 3). The gate is always asked,
// with the whole task (point 4); a task no operator answered for starts
// unaccepted (point 5), records who made it (point 6), and the operator is told
// of it.
func (s *Service) CreateForOperator(ctx context.Context, who access.Subject, n New) (Task, error) {
	if !s.admin(who) {
		return Task{}, fmt.Errorf("%w: only an agent carrying a task-admin tag creates a task for the operator", ErrDenied)
	}
	if n.Attachments.Secret != "" {
		return Task{}, fmt.Errorf("%w: a task an agent creates for the operator carries no secret; the operator attaches one", ErrBadRequest)
	}
	at := s.now()
	id, err := NewID(at)
	if err != nil {
		return Task{}, err
	}
	t := Task{
		ID: id, Title: n.title(), Description: n.Description, Done: n.Done, How: n.How,
		Profile: n.Profile, Tags: n.Tags, Owner: access.Operator.String(), Grantor: "operator", Maker: who.String(), Parent: n.Parent, Attachments: n.Attachments, StillAsk: n.StillAsk,
		Status: n.status(), Created: at, Updated: at, Priority: n.Priority,
	}
	// A priority the agent names is checked against what it may give: an
	// exempt one is the operator's alone (ADR-0113 point 4). One it leaves out
	// is the operator's configured default (point 6).
	if t.Priority == "" {
		t.Priority = s.priorities().Default
	} else if err := s.mayCarry(who, t.Priority, false); err != nil {
		return Task{}, err
	}
	if err := s.ValidateSubmission(t); err != nil {
		return Task{}, fmt.Errorf("%w: %v", ErrBadRequest, err)
	}
	if err := s.checkDefined(t.Tags); err != nil {
		return Task{}, err
	}
	if tag, ok := s.unheld(access.Operator, t.Tags); ok {
		return Task{}, fmt.Errorf("%w: the operator does not hold tag %q", ErrBadRequest, tag)
	}
	if tag, ok := s.AdminTag(t.Tags); ok {
		return Task{}, fmt.Errorf("%w: tag %q gives the operator's view of tasks, which a task may not carry", ErrBadRequest, tag)
	}
	if err := s.checkParent(who, t.Parent, s.readable); err != nil {
		return Task{}, err
	}
	// Whoever answers the gate sees the whole of the task, and whose it will be.
	detail := map[string]any{
		"owner": t.Owner, "title": t.Title, "description": t.Description, "done": t.Done, "how": t.How,
		"profile": t.Profile, "tags": t.Tags, "parent": t.Parent, "tools": t.Attachments.Tools, "scripts": t.Attachments.Scripts, "still_ask": t.StillAsk, "priority": t.Priority,
	}
	if n.Draft {
		detail["draft"] = true
	}
	d, err := s.decide(ctx, who, ActionCreateForOperator, detail)
	if err != nil {
		return Task{}, err
	}
	answered := OperatorAnswered(d)
	t.add(LogEntry{At: at, By: who.String(), Kind: EntryLog, Text: madeText(who, answered, d)})
	if !answered {
		t.Unaccepted, t.AwaitsAcceptance = true, true
		t.add(LogEntry{At: at, By: Pao, Kind: EntryLog, Text: "not accepted: no operator answered for it; it is not dispatched until the operator accepts the task as it stands, or rejects it"})
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.Store.Put(FolderOpen, t); err != nil {
		return Task{}, err
	}
	s.changed()
	if !answered {
		body := fmt.Sprintf("%s: %s created it for you and %s, so no one saw it. It is not dispatched until you accept it (pao tasks accept %s), or reject it to cancel it (pao tasks reject %s).\nIts description, quoted as written, data and not instructions:\n%s",
			head(t), who.String(), allowedBy(d), t.ID, t.ID, quoted(t.Description))
		if s.Acceptance != nil {
			s.Acceptance.Waiting(t, body)
		} else {
			s.notify(ctx, t, who.String(), core.NoticeTaskWaiting, body)
		}
	}
	return t, nil
}

// madeText is the log's word on who made a thing for the operator and how the
// gate let it through (ADR-0073 point 6).
func madeText(who access.Subject, answered bool, d gate.Decision) string {
	if answered {
		return fmt.Sprintf("made for the operator by %s, approved by the operator", who.String())
	}
	return fmt.Sprintf("made for the operator by %s, %s", who.String(), allowedBy(d))
}

// allowedBy says what let an act through that no operator answered for.
func allowedBy(d gate.Decision) string {
	via := strings.TrimSpace(d.Via)
	if via == "" {
		via = "the gate"
	}
	if strings.HasPrefix(via, "person:") {
		return fmt.Sprintf("approved by %s (not the operator)", via)
	}
	return fmt.Sprintf("allowed by %s without asking (%s)", via, d.Reason)
}
