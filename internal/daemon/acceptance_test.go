package daemon

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/command"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
)

type acceptanceGate struct{}

func (acceptanceGate) Decide(context.Context, gate.Request) gate.Decision {
	return gate.Decision{Allow: true, Via: "rule"}
}
func (acceptanceGate) Denied(string, json.RawMessage) (string, bool) { return "", false }

type acceptanceChat struct {
	asked     chan core.Message
	delivered chan struct{}
	closed    chan string
	records   []core.Message
}

func (c *acceptanceChat) AskOperators(ctx context.Context, m core.Message) (core.Message, error) {
	c.asked <- m
	select {
	case <-c.delivered:
	case <-ctx.Done():
		return core.Message{}, ctx.Err()
	}
	return core.Message{ID: "receipt"}, nil
}
func (c *acceptanceChat) RecordOperators(_ context.Context, m core.Message) {
	c.records = append(c.records, m)
}
func (c *acceptanceChat) CloseActions(_ context.Context, id, outcome string) error {
	c.closed <- id + " " + outcome
	return nil
}

func TestTaskAcceptance(t *testing.T) {
	for _, via := range []string{"Accept", "Reject", "UI", "CLI", "RestartAccept", "RestartReject"} {
		t.Run(via, func(t *testing.T) {
			c := &acceptanceChat{asked: make(chan core.Message, 1), delivered: make(chan struct{}), closed: make(chan string, 1)}
			s := &task.Service{Store: &task.Store{Root: t.TempDir()}, Gate: acceptanceGate{}, Carries: func(string) []string { return []string{"admin"} }, TaskAdmin: func(tag string) bool { return tag == "admin" }, Notify: func(context.Context, string, core.Notice, string) { t.Fatal("duplicate notice") }}
			a := &taskAcceptance{tasks: s, layer: c, label: func() string { return "pao" }}
			s.Acceptance = a
			cmd := chatCommands{acceptance: a}
			ctx := t.Context()
			made, err := s.CreateForOperator(ctx, access.Agent("helper"), task.New{Title: "Report", Description: "Private details", Done: "posted", Tags: []string{"reports"}, Profile: "writer"})
			require.NoError(t, err)
			require.True(t, made.AwaitsAcceptance)
			var m core.Message
			select {
			case m = <-c.asked:
			case <-time.After(time.Second):
				t.Fatal("missing ask")
			}
			for _, part := range []string{"Report", "agent:helper", "reports", "writer", "pao tasks show " + made.ID} {
				require.Contains(t, m.Text, part)
			}
			require.NotContains(t, m.Text, made.Description)
			require.Equal(t, []core.Action{{Label: "Accept", Command: "/pao allow " + made.ID}, {Label: "Reject", Command: "/pao deny " + made.ID}}, m.Actions)
			require.Error(t, cmd.Decide(ctx, command.By{Operator: true}, made.ID, "always", ""))
			require.Len(t, c.records, 1)
			require.Contains(t, c.records[0].Text, made.Description)
			actionLabel, restarted := strings.CutPrefix(via, "Restart")
			if restarted {
				fresh := &taskAcceptance{tasks: s, layer: c, label: a.label}
				s.Acceptance = fresh
				cmd.acceptance = fresh
			}
			switch via {
			case "UI":
				_, err = s.Accept(ctx, access.Operator, made.ID)
			case "CLI":
				_, err = s.Reject(ctx, access.Operator, made.ID, "")
			default:
				for _, action := range m.Actions {
					if action.Label == actionLabel {
						parts := strings.Fields(action.Command)
						err = cmd.Decide(ctx, command.By{Operator: true}, parts[2], parts[1], "")
					}
				}
			}
			close(c.delivered)
			require.NoError(t, err)
			got, folder, err := s.Store.Get(made.ID)
			require.NoError(t, err)
			require.False(t, got.AwaitsAcceptance)
			outcome := "accepted"
			if actionLabel == "Reject" || via == "CLI" {
				outcome = "rejected"
				require.Equal(t, task.Canceled, got.Status)
				require.Equal(t, task.FolderArchive, folder)
			} else {
				require.False(t, got.Unaccepted)
				require.Equal(t, task.FolderOpen, folder)
			}
			require.Len(t, c.records, 2)
			require.Contains(t, c.records[1].Text, outcome)
			require.ErrorIs(t, cmd.Decide(ctx, command.By{Operator: true}, made.ID, "allow", ""), gate.ErrNoSuchQuestion)
			if restarted {
				return
			}
			select {
			case result := <-c.closed:
				require.Equal(t, "receipt "+outcome, result)
			case <-time.After(time.Second):
				t.Fatal("buttons still open")
			}
		})
	}
}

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
