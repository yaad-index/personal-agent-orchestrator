package task

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
)

// TestATaskAdminAgentCreatesTheOperatorsTaskAndTheOperatorsAnswerAcceptsIt pins
// ADR-0073 points 1, 2, 4 and 6: the task is the operator's, checked as the
// operator's, the whole of it put to the gate under its own action, and who
// made it recorded.
func TestATaskAdminAgentCreatesTheOperatorsTaskAndTheOperatorsAnswerAcceptsIt(t *testing.T) {
	s, fg, h := stewardService(t)
	fg.via = "operator"
	ctx := context.Background()
	parent, err := s.Create(ctx, access.Agent("bee"), newTask("r"))
	require.NoError(t, err)
	fg.asked = nil
	n := newTask("r")
	n.How, n.Parent, n.StillAsk = "skill: weekly-report", parent.ID, true
	n.Attachments = Attachments{Tools: []string{"Read"}, Scripts: []string{"scripts/report.sh"}}
	boss := access.Agent("boss")
	got, err := s.CreateForOperator(ctx, boss, n)
	require.NoError(t, err)
	assert.Equal(t, "operator", got.Owner, "the operator's, though boss holds no tag r")
	assert.Equal(t, "agent:boss", got.Maker)
	assert.False(t, got.Unaccepted, "the operator answered for it")
	assert.True(t, got.StillAsk)
	require.NotEmpty(t, got.Log)
	assert.Equal(t, "made for the operator by agent:boss, approved by the operator", got.Log[len(got.Log)-1].Text)

	require.Len(t, fg.asked, 1)
	assert.Equal(t, ActionCreateForOperator, fg.asked[0].Tool)
	assert.Equal(t, "boss", fg.asked[0].Agent)
	var in map[string]any
	require.NoError(t, json.Unmarshal(fg.asked[0].Input, &in))
	assert.Equal(t, map[string]any{
		"profile": "writer", "owner": "operator", "title": "Weekly report", "description": "Write the weekly report.", "done": "The report is posted.",
		"how": "skill: weekly-report", "tags": []any{"r"}, "parent": parent.ID, "tools": []any{"Read"}, "scripts": []any{"scripts/report.sh"}, "still_ask": true, "priority": "normal",
	}, in, "the whole task is shown")
	assert.Empty(t, h.owners.all(), "the operator saw it; nothing to tell")

	e, err := s.Get(ctx, access.Operator, got.ID)
	require.NoError(t, err)
	assert.Equal(t, got, e.Task)
}

// TestATaskARuleAllowedStartsUnacceptedAndTheOperatorIsTold pins ADR-0073
// points 5 and 6.
func TestATaskARuleAllowedStartsUnacceptedAndTheOperatorIsTold(t *testing.T) {
	for _, via := range []string{"rule", "judge", ""} {
		s, fg, h := stewardService(t)
		fg.via = via
		ctx := context.Background()
		got, err := s.CreateForOperator(ctx, access.Agent("boss"), newTask("r"))
		require.NoError(t, err, via)
		assert.True(t, got.Unaccepted, via)
		require.Len(t, h.owners.all(), 1, via)
		assert.Contains(t, h.owners.all()[0], "operator: ", via)
		assert.Contains(t, h.owners.all()[0], "pao tasks accept "+got.ID, via)
		assert.Contains(t, h.owners.all()[0], "> Write the weekly report.", via)

		acc, err := s.Accept(ctx, access.Operator, got.ID)
		require.NoError(t, err, via)
		assert.False(t, acc.Unaccepted, via)
		assert.Equal(t, "agent:boss", acc.Maker, via)
	}
}

// TestWhatIsNotTheAgentsToCreateIsRefusedBeforeTheGate pins ADR-0073 points
// 1 to 3. The operator holds every tag (ADR-0068 point 4), so no tag is
// refused for want of holding it; boss holding none of them does not matter.
func TestWhatIsNotTheAgentsToCreateIsRefusedBeforeTheGate(t *testing.T) {
	s, fg := adminService(t)
	ctx := context.Background()
	hidden, err := s.Create(ctx, access.Agent("wasp"), newTask("x"))
	require.NoError(t, err)
	fg.asked = nil
	for name, c := range map[string]struct {
		who  access.Subject
		n    func() New
		want error
	}{
		"an agent without a task-admin tag": {access.Agent("bee"), func() New { return newTask("r") }, ErrDenied},
		"the operator":                      {access.Operator, func() New { return newTask("r") }, ErrDenied},
		"a secret": {access.Agent("boss"), func() New {
			n := newTask("r")
			n.Attachments.Secret = "report-api"
			return n
		}, ErrBadRequest},
		"a task-admin tag": {access.Agent("boss"), func() New { return newTask("r", "taskmaster") }, ErrBadRequest},
		"a parent out of view": {access.Agent("boss"), func() New {
			n := newTask("r")
			n.Parent = hidden.ID
			return n
		}, ErrNotFound},
		"not whole": {access.Agent("boss"), func() New {
			n := newTask("r")
			n.Done = ""
			return n
		}, ErrBadRequest},
	} {
		_, err := s.CreateForOperator(ctx, c.who, c.n())
		assert.ErrorIs(t, err, c.want, name)
		if c.want == ErrNotFound {
			assert.ErrorContains(t, err, hidden.ID)
			assert.ErrorContains(t, err, "omit parent")
		}
	}
	assert.Empty(t, fg.asked, "none reached the gate")
	all, err := s.Store.List()
	require.NoError(t, err)
	assert.Len(t, all, 1, "nothing was made but wasp's own")
}

// TestACreateTheGateRefusesMakesNothing pins ADR-0073 point 4.
func TestACreateTheGateRefusesMakesNothing(t *testing.T) {
	s, fg := adminService(t)
	fg.deny = true
	_, err := s.CreateForOperator(context.Background(), access.Agent("boss"), newTask("r"))
	assert.ErrorIs(t, err, ErrDenied)
	fg.deny = false
	all, err := s.List(context.Background(), access.Operator)
	require.NoError(t, err)
	assert.Empty(t, all)
}

// TestATaskATriggerFiresIsAsAcceptedAsTheTrigger pins ADR-0073 point 5 at
// creation: only an operator's task starts unaccepted this way.
func TestATaskATriggerFiresIsAsAcceptedAsTheTrigger(t *testing.T) {
	s, _ := adminService(t)
	ctx := context.Background()
	n := newTask("r")
	n.Trigger, n.Unaccepted, n.Maker = "sweep", true, "agent:boss"
	got, err := s.Create(ctx, access.Operator, n)
	require.NoError(t, err)
	assert.True(t, got.Unaccepted)
	assert.Equal(t, "agent:boss", got.Maker)
	require.NotEmpty(t, got.Log)
	assert.Contains(t, got.Log[0].Text, "trigger sweep, which fired it, is not accepted")

	agents, err := s.Create(ctx, access.Agent("bee"), n)
	require.NoError(t, err)
	assert.False(t, agents.Unaccepted, "only the operator's task has standing authorization to turn off")

	n.Unaccepted = false
	got, err = s.Create(ctx, access.Operator, n)
	require.NoError(t, err)
	assert.False(t, got.Unaccepted)
	assert.Empty(t, got.Log)
}
