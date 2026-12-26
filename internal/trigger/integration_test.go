package trigger

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
)

type grantsOf map[string][]access.Grant

func (g grantsOf) Of(s access.Subject) []access.Grant { return g[s.String()] }

type serviceGate struct{ fakeGate }

func (serviceGate) Denied(string, json.RawMessage) (string, bool) { return "", false }

// TestAnAgentSetTriggerFiresTheOperatorsTasksThroughTheTaskService pins
// ADR-0073 end to end over pao's own task service: a trigger a task-admin
// agent set under a rule fires the operator's task unaccepted, and once the
// operator accepts the trigger, accepted.
func TestAnAgentSetTriggerFiresTheOperatorsTasksThroughTheTaskService(t *testing.T) {
	g := &serviceGate{fakeGate{d: byRule}}
	svc := &task.Service{
		Store:     &task.Store{Root: filepath.Join(t.TempDir(), "tasks")},
		Auth:      access.Matrix{Grants: grantsOf{"operator": {{Subject: access.Operator, Kind: access.ResourceAgent, Tag: "reports"}}}},
		Carries:   func(agent string) []string { return map[string][]string{"clerk": {"taskmaster"}}[agent] },
		TaskAdmin: func(tag string) bool { return tag == "taskmaster" },
		Gate:      g,
	}
	e := &Engine{Store: &Store{Dir: t.TempDir()}, Tasks: svc, Gate: g}
	ctx := context.Background()

	_, err := e.SetForOperator(ctx, clerk, report("sweep", Signal{Kind: SignalManual}))
	require.NoError(t, err)
	made, err := e.FireForOperator(ctx, clerk, "sweep", "")
	require.NoError(t, err)
	got, err := svc.Get(ctx, access.Operator, made.ID)
	require.NoError(t, err)
	assert.Equal(t, "operator", got.Task.Owner)
	assert.Equal(t, "agent:clerk", got.Task.Maker)
	assert.True(t, got.Task.Unaccepted, "fired by a trigger no operator answered for")
	_, err = svc.Cancel(ctx, access.Operator, made.ID, "")
	require.NoError(t, err)

	_, err = e.Accept("sweep")
	require.NoError(t, err)
	made, err = e.Fire(ctx, "sweep", FireInput{})
	require.NoError(t, err)
	assert.False(t, made.Unaccepted)
	assert.Empty(t, made.Maker, "the operator fired it")

	notAdmin := access.Subject{Kind: access.KindAgent, Name: "bee"}
	_, err = e.SetForOperator(ctx, notAdmin, report("other", Signal{Kind: SignalManual}))
	assert.ErrorIs(t, err, ErrForbidden)
}
