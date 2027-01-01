package daemon

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
)

type acceptanceGate struct{}

func (acceptanceGate) Decide(context.Context, gate.Request) gate.Decision {
	return gate.Decision{Allow: true, Via: "rule"}
}
func (acceptanceGate) Denied(string, json.RawMessage) (string, bool) { return "", false }

func TestTaskAPIHidesAnotherCallersTask(t *testing.T) {
	s := &task.Service{Store: &task.Store{Root: t.TempDir()}, Gate: acceptanceGate{}}
	ctx := t.Context()
	made, err := s.Create(ctx, access.Operator, task.New{Title: "Report", Description: "Private details", Done: "posted", Tags: []string{"reports"}, Profile: "writer"})
	require.NoError(t, err)
	api := taskAPI{svc: s}
	other := access.Person("other")
	_, err = api.Get(ctx, other, made.ID)
	require.ErrorIs(t, err, task.ErrNotFound)
	_, err = api.Cancel(ctx, other, made.ID, "cancel")
	require.Error(t, err)
	_, err = api.Get(ctx, access.Operator, made.ID)
	require.NoError(t, err)
}
