package task

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
)

// acceptanceDispatcher is stewardService with a dispatcher over a fleet of
// one free agent, bee, carrying tag r.
func acceptanceDispatcher(t *testing.T) (*Dispatcher, *Service, *fakeFleet, *fakeGate, *heard) {
	t.Helper()
	s, fg, h := stewardService(t)
	fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "bee", Tags: []string{"r"}, Account: "sub", Running: true}}}
	return NewDispatcher(s, fleet, headroomOf{"sub": true}), s, fleet, fg, h
}

// TestAnUnacceptedOperatorTaskIsNotDispatchedUntilAccepted pins ADR-0073
// point 5: a task an agent made for the operator that a rule or a mode, skip
// mode among them, let through without the operator's answer is not assigned
// before the operator accepts it; once accepted it is dispatched.
func TestAnUnacceptedOperatorTaskIsNotDispatchedUntilAccepted(t *testing.T) {
	for _, via := range []string{gate.ViaMode, "rule", "judge", ""} {
		t.Run("via "+via, func(t *testing.T) {
			d, s, fleet, fg, _ := acceptanceDispatcher(t)
			fg.via = via
			ctx := context.Background()
			tk, err := s.CreateForOperator(ctx, access.Agent("boss"), newTask("r"))
			require.NoError(t, err)
			assert.True(t, tk.Unaccepted)
			assert.True(t, tk.AwaitsAcceptance)

			d.Pass(ctx)
			d.Pass(ctx)
			got := get(t, s, tk.ID)
			assert.Equal(t, Open, got.Status, "not dispatched before acceptance")
			assert.Empty(t, got.Assignee)
			assert.Empty(t, fleet.sent("bee"), "the agent was never told of it")
			assert.Contains(t, last(got).Text, "waiting: not accepted")

			acc, err := s.Accept(ctx, access.Operator, tk.ID)
			require.NoError(t, err)
			assert.False(t, acc.Unaccepted)
			assert.False(t, acc.AwaitsAcceptance)

			d.Pass(ctx)
			got = get(t, s, tk.ID)
			assert.Equal(t, Assigned, got.Status, "accepted, it is dispatched")
			assert.Equal(t, "bee", got.Assignee)
			require.Len(t, fleet.sent("bee"), 1)
		})
	}
}

// TestATaskTheOperatorAnsweredForIsDispatchedAtOnce: the operator's answer
// at the gate accepts what it made (ADR-0073 point 5), so nothing holds it.
func TestATaskTheOperatorAnsweredForIsDispatchedAtOnce(t *testing.T) {
	d, s, _, fg, _ := acceptanceDispatcher(t)
	fg.via = "operator"
	ctx := context.Background()
	tk, err := s.CreateForOperator(ctx, access.Agent("boss"), newTask("r"))
	require.NoError(t, err)
	assert.False(t, tk.AwaitsAcceptance)
	d.Pass(ctx)
	assert.Equal(t, "bee", get(t, s, tk.ID).Assignee)
}

// TestATaskAnUnacceptedTriggerFiredIsNotDispatchedUntilAccepted pins
// ADR-0073 point 5 for a trigger an agent set unseen: each task it fires
// waits for the operator.
func TestATaskAnUnacceptedTriggerFiredIsNotDispatchedUntilAccepted(t *testing.T) {
	d, s, fleet, _, _ := acceptanceDispatcher(t)
	ctx := context.Background()
	n := newTask("r")
	n.Trigger, n.Unaccepted = "nightly", true
	tk, err := s.Create(ctx, access.Operator, n)
	require.NoError(t, err)
	assert.True(t, tk.AwaitsAcceptance)

	// A later accepted task of the same trigger is not held behind it.
	n2 := newTask("r")
	n2.Trigger = "nightly"
	other, err := s.Create(ctx, access.Operator, n2)
	require.NoError(t, err)

	d.Pass(ctx)
	assert.Empty(t, get(t, s, tk.ID).Assignee, "not dispatched before acceptance")
	assert.Equal(t, "bee", get(t, s, other.ID).Assignee, "a held task holds no trigger's turn")
	require.Len(t, fleet.sent("bee"), 1)
}

// TestADraftAnAgentPromotesUnseenIsNotDispatchedUntilAccepted pins ADR-0073
// point 5 for promoting the operator's draft under a rule or mode.
func TestADraftAnAgentPromotesUnseenIsNotDispatchedUntilAccepted(t *testing.T) {
	d, s, _, fg, _ := acceptanceDispatcher(t)
	fg.via = gate.ViaMode
	ctx := context.Background()
	op := draftOf(t, s, access.Operator, newTask("r"))
	got, err := s.PromoteForOperator(ctx, access.Agent("boss"), op.ID)
	require.NoError(t, err)
	assert.True(t, got.AwaitsAcceptance)
	d.Pass(ctx)
	assert.Empty(t, get(t, s, op.ID).Assignee)

	_, err = s.Accept(ctx, access.Operator, op.ID)
	require.NoError(t, err)
	d.Pass(ctx)
	assert.Equal(t, "bee", get(t, s, op.ID).Assignee)
}

// TestADraftAnAgentPromotesWithTheOperatorsAnswerIsDispatchedAfterReload
// pins the operator's answer at the gate across a reload: the promotion is
// not held, its standing authorization stays off (ADR-0115 point 3), and a
// fresh read of the stored file does not hold it, while the unseen promotion
// beside it is still held.
func TestADraftAnAgentPromotesWithTheOperatorsAnswerIsDispatchedAfterReload(t *testing.T) {
	d, s, fleet, fg, _ := acceptanceDispatcher(t)
	ctx := context.Background()
	fg.via = "operator"
	answered := draftOf(t, s, access.Operator, newTask("r"))
	got, err := s.PromoteForOperator(ctx, access.Agent("boss"), answered.ID)
	require.NoError(t, err)
	assert.True(t, got.Unaccepted, "standing authorization stays off")
	assert.False(t, got.AwaitsAcceptance)

	fg.via = gate.ViaMode
	unseen := draftOf(t, s, access.Operator, newTask("r"))
	_, err = s.PromoteForOperator(ctx, access.Agent("boss"), unseen.ID)
	require.NoError(t, err)

	reloaded := get(t, s, answered.ID)
	assert.True(t, reloaded.Unaccepted)
	assert.False(t, reloaded.AwaitsAcceptance, "a reload does not hold it")
	assert.True(t, get(t, s, unseen.ID).AwaitsAcceptance)

	d.Pass(ctx)
	assert.Equal(t, "bee", get(t, s, answered.ID).Assignee)
	assert.Empty(t, get(t, s, unseen.ID).Assignee, "the unseen promotion is still held")
	require.Len(t, fleet.sent("bee"), 1)
}

// TestRejectingAnUnacceptedTaskCancelsItCleanly pins the reject action beside
// accept (ADR-0073 points 5 and 6): the task is canceled and archived with the
// reason, never dispatched, and only the operator rejects.
func TestRejectingAnUnacceptedTaskCancelsItCleanly(t *testing.T) {
	d, s, fleet, fg, _ := acceptanceDispatcher(t)
	fg.via = gate.ViaMode
	ctx := context.Background()
	tk, err := s.CreateForOperator(ctx, access.Agent("boss"), newTask("r"))
	require.NoError(t, err)

	_, err = s.Reject(ctx, access.Agent("boss"), tk.ID, "")
	assert.ErrorIs(t, err, ErrDenied, "only the operator rejects")

	got, err := s.Reject(ctx, access.Operator, tk.ID, "not now")
	require.NoError(t, err)
	assert.Equal(t, Canceled, got.Status)
	assert.Equal(t, LogEntry{At: at, By: "operator", Kind: EntryStatus, Status: Canceled, Text: "rejected by the operator, not accepted: not now"}, last(got))

	e, err := s.Get(ctx, access.Operator, tk.ID)
	require.NoError(t, err)
	assert.Equal(t, FolderArchive, e.Folder)

	d.Pass(ctx)
	assert.Empty(t, fleet.sent("bee"), "a rejected task never runs")

	_, err = s.Reject(ctx, access.Operator, tk.ID, "")
	assert.ErrorIs(t, err, ErrBadRequest, "already over")
	_, err = s.Accept(ctx, access.Operator, tk.ID)
	assert.ErrorIs(t, err, ErrBadRequest, "a rejected task is not accepted afterwards")
}

// TestOnlyAnUnacceptedTaskIsRejected: a task with nothing unaccepted in it is
// canceled, not rejected.
func TestOnlyAnUnacceptedTaskIsRejected(t *testing.T) {
	s, _, _ := stewardService(t)
	tk, err := s.Create(context.Background(), access.Operator, newTask("r"))
	require.NoError(t, err)
	_, err = s.Reject(context.Background(), access.Operator, tk.ID, "")
	assert.ErrorIs(t, err, ErrBadRequest)
	assert.ErrorContains(t, err, "cancel it instead")
}

// TestRejectingAWorkedUnacceptedTaskTellsItsAssigneeToStop: a task someone
// else commented on while it ran is unaccepted too; rejecting it cancels it
// and its assignee is told to stop.
func TestRejectingAWorkedUnacceptedTaskTellsItsAssigneeToStop(t *testing.T) {
	s, _, h := stewardService(t)
	ctx := context.Background()
	tk := worked(t, s, access.Operator)
	_, err := s.Comment(ctx, access.Agent("boss"), tk.ID, "also do this")
	require.NoError(t, err)
	require.True(t, get(t, s, tk.ID).Unaccepted)

	got, err := s.Reject(ctx, access.Operator, tk.ID, "")
	require.NoError(t, err)
	assert.Equal(t, Canceled, got.Status)
	require.NotEmpty(t, h.told)
	assert.Contains(t, h.told[len(h.told)-1], "bee: Task "+tk.ID+" (Weekly report) was rejected by the operator and canceled. Stop working on it.")
}

// TestARejectedTaskRetriedWaitsForAcceptance: a retry is a fresh first run,
// so a rejected task the operator retries is not dispatched until it is
// accepted (ADR-0073 point 5).
func TestARejectedTaskRetriedWaitsForAcceptance(t *testing.T) {
	d, s, fleet, fg, _ := acceptanceDispatcher(t)
	fg.via = "rule"
	ctx := context.Background()
	tk, err := s.CreateForOperator(ctx, access.Agent("boss"), newTask("r"))
	require.NoError(t, err)
	_, err = s.Reject(ctx, access.Operator, tk.ID, "")
	require.NoError(t, err)

	got, err := s.Retry(ctx, access.Operator, tk.ID)
	require.NoError(t, err)
	assert.Equal(t, Open, got.Status)
	assert.True(t, got.AwaitsAcceptance, "the retried task waits again")

	d.Pass(ctx)
	assert.Empty(t, get(t, s, tk.ID).Assignee, "not dispatched before acceptance")
	assert.Empty(t, fleet.sent("bee"))

	_, err = s.Accept(ctx, access.Operator, tk.ID)
	require.NoError(t, err)
	d.Pass(ctx)
	assert.Equal(t, "bee", get(t, s, tk.ID).Assignee, "accepted, it is dispatched")
}

// TestATaskWorkedThenEditedAndRetriedWaitsForAcceptance: a task an agent
// changed while it ran, then canceled and retried, carries text the operator
// has not accepted into a fresh run, so it waits too.
func TestATaskWorkedThenEditedAndRetriedWaitsForAcceptance(t *testing.T) {
	s, _, _ := stewardService(t)
	ctx := context.Background()
	tk := worked(t, s, access.Operator)
	_, err := s.Comment(ctx, access.Agent("boss"), tk.ID, "also do this")
	require.NoError(t, err)
	got := get(t, s, tk.ID)
	require.True(t, got.Unaccepted)
	assert.False(t, got.AwaitsAcceptance, "an edit mid-run does not stop the run")

	_, err = s.Cancel(ctx, access.Operator, tk.ID, "")
	require.NoError(t, err)
	got = get(t, s, tk.ID)
	got.Assignee = ""
	require.NoError(t, s.Store.Put(FolderArchive, got))
	got, err = s.Retry(ctx, access.Operator, tk.ID)
	require.NoError(t, err)
	assert.True(t, got.AwaitsAcceptance)
}

// legacyTask is a task file as a node saved it before awaits_acceptance
// existed: open, never handed out, unaccepted since it went live, with the
// log line that said so then.
const legacyTask = `id: %[1]s
title: Weekly report
description: Write the weekly report.
done: The report is posted.
profile: writer
tags:
    - r
owner: operator
status: open
created: 2026-11-21T18:30:00Z
updated: 2026-11-21T18:30:00Z
unaccepted: true
log:
    - at: 2026-11-21T18:30:00Z
      by: agent:boss
      kind: log
      text: made by agent:boss for the operator, under a rule
%[3]s    - at: 2026-11-21T18:30:00Z
      by: pao
      kind: log
      text: '%[2]s'
`

// legacyUnanswered is the log entry a task made for the operator unanswered
// went live with, before awaits_acceptance existed.
const legacyUnanswered = `    - at: 2026-11-21T18:30:00Z
      by: pao
      kind: log
      text: 'standing authorization off: no operator answered for it; every run of it goes to the gate until the operator accepts the task as it stands'
`

// legacyAccepted is an acceptance logged before a later edit: it clears
// every mark the task went live with.
const legacyAccepted = `    - at: 2026-11-21T18:30:30Z
      by: operator
      kind: log
      text: 'accepted as it stands: standing authorization on again'
`

// TestALegacyUnacceptedTaskIsHeldOnUpgrade pins the upgrade: queued work
// saved before awaits_acceptance existed, unaccepted from the start and
// never handed out, is held as it would be had it been made now; one made
// unaccepted by a later edit, accepted since, or already handed out, is not.
func TestALegacyUnacceptedTaskIsHeldOnUpgrade(t *testing.T) {
	const editedText = "standing authorization off: agent:boss edited it; every run of it goes to the gate until the operator accepts the task as it stands"
	cases := map[string]struct {
		text   string
		before string
		status string
		held   bool
	}{
		"made unanswered, accepted, then edited": {text: editedText, before: legacyUnanswered + legacyAccepted},
		"made for the operator unanswered":       {text: "standing authorization off: no operator answered for it; every run of it goes to the gate until the operator accepts the task as it stands", held: true},
		"fired by an unaccepted trigger":         {text: "standing authorization off: trigger nightly, which fired it, is not accepted; every run of it goes to the gate until the operator accepts the task as it stands", held: true},
		"edited before it was handed out":        {text: "standing authorization off: agent:boss edited it; every run of it goes to the gate until the operator accepts the task as it stands"},
		"handed out before":                      {text: "standing authorization off: no operator answered for it; every run of it goes to the gate until the operator accepts the task as it stands", status: "assigned"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			d, s, fleet, _, _ := acceptanceDispatcher(t)
			ctx := context.Background()
			tk, err := s.Create(ctx, access.Operator, newTask("r"))
			require.NoError(t, err)
			file := fmt.Sprintf(legacyTask, tk.ID, c.text, c.before)
			if c.status != "" {
				file += "    - at: 2026-11-21T18:31:00Z\n      by: pao\n      kind: status\n      status: " + c.status + "\n      text: assigned to bee\n" +
					"    - at: 2026-11-21T18:32:00Z\n      by: pao\n      kind: status\n      status: open\n      text: released\n"
			}
			require.NoError(t, os.WriteFile(filepath.Join(s.Store.Root, FolderOpen, tk.ID+".yaml"), []byte(file), 0o600))

			got := get(t, s, tk.ID)
			assert.Equal(t, c.held, got.AwaitsAcceptance)
			d.Pass(ctx)
			if c.held {
				assert.Empty(t, get(t, s, tk.ID).Assignee, "held until accepted")
				assert.Empty(t, fleet.sent("bee"))
				_, err = s.Accept(ctx, access.Operator, tk.ID)
				require.NoError(t, err)
				d.Pass(ctx)
			}
			assert.Equal(t, "bee", get(t, s, tk.ID).Assignee)
		})
	}
}
