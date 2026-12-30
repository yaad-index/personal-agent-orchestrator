package mcpsrv

import (
	"context"
	"errors"
	"maps"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/trigger"
)

type fakeTriggers struct {
	calls *[]string
	set   *[]trigger.Trigger
	err   error
	// fired is what a firing made; zero for a reminder
	fired task.Task
}

func newFakeTriggers() fakeTriggers {
	return fakeTriggers{calls: &[]string{}, set: &[]trigger.Trigger{}}
}

func (f fakeTriggers) SetForOperator(_ context.Context, who access.Subject, t trigger.Trigger) (trigger.Trigger, error) {
	*f.calls = append(*f.calls, "set "+who.String()+" "+t.Name)
	*f.set = append(*f.set, t)
	t.Owner, t.Maker, t.State, t.KeyHash = "operator", who.String(), trigger.Active, "not to be shown"
	return t, f.err
}

func (f fakeTriggers) FireWithInput(_ context.Context, who access.Subject, name string, in trigger.FireInput) (task.Task, error) {
	*f.calls = append(*f.calls, "fire "+who.String()+" "+name+" "+in.Payload)
	return f.fired, f.err
}

func TestTheTriggerToolsAreOfferedWithTriggers(t *testing.T) {
	res := staticResolver{"b": access.Agent("boss")}
	url := serve(t, sampleOps, res, WithTriggers(newFakeTriggers()))
	got := listed(t, connect(t, url, "b"))
	for _, name := range TriggerTools {
		assert.Contains(t, got, name)
	}

	url = serve(t, sampleOps, res)
	for _, name := range TriggerTools {
		assert.NotContains(t, listed(t, connect(t, url, "b")), name, "no triggers, no trigger tools")
	}
}

func TestSetOperatorTriggerPassesWhatTheAgentWritesAndShowsNoKeyHash(t *testing.T) {
	ft := newFakeTriggers()
	url := serve(t, sampleOps, staticResolver{"b": access.Agent("boss")}, WithTriggers(ft))
	cs := connect(t, url, "b")
	out := structured[triggerOutput](t, cs, ToolSetOperatorTrigger, map[string]any{
		"name": "sweep", "signal": "call", "secret": "bank", "weekly": "Sun 03:00",
		"profile": "writer", "title": "Sweep", "description": "Sweep the archive.", "done": "Swept.", "how": "skill: sweep", "tags": []string{"archive"},
		"tools": []string{"Read"}, "scripts": []string{"s.sh"}, "still_ask": true,
	})
	assert.Equal(t, "agent:boss", out.Trigger.Maker)
	assert.Empty(t, out.Trigger.KeyHash, "a key's hash is pao's alone")
	assert.Equal(t, []trigger.Trigger{{
		Name: "sweep", Signal: trigger.Signal{Kind: "call", Weekly: "Sun 03:00"},
		Task: trigger.Spec{Profile: "writer", Title: "Sweep", Description: "Sweep the archive.", Done: "Swept.", How: "skill: sweep", Tags: []string{"archive"},
			Attachments: task.Attachments{Secret: "bank", Tools: []string{"Read"}, Scripts: []string{"s.sh"}}, StillAsk: true},
	}}, *ft.set)

	structured[triggerOutput](t, cs, ToolSetOperatorTrigger, map[string]any{"name": "renew", "signal": "manual", "notify": "Renew the insurance."})
	require.Len(t, *ft.set, 2)
	assert.Equal(t, "Renew the insurance.", (*ft.set)[1].Notify)

	for _, extra := range []map[string]any{{"owner": "agent:boss"}, {"state": "active"}, {"key_hash": "x"}} {
		args := map[string]any{"name": "sweep", "signal": "manual", "notify": "x"}
		maps.Copy(args, extra)
		isErr, _ := toolText(t, cs, ToolSetOperatorTrigger, args)
		assert.True(t, isErr, "the tool takes no %v", extra)
	}
}

func TestFireTriggerPassesTheNameAndPayloadAndSaysWhatItMade(t *testing.T) {
	ft := newFakeTriggers()
	ft.fired = task.Task{ID: "t-20261121-183000-abcdef", Owner: "operator", Status: task.Open}
	url := serve(t, sampleOps, staticResolver{"b": access.Agent("boss")}, WithTriggers(ft))
	cs := connect(t, url, "b")
	out := structured[fireTriggerOutput](t, cs, ToolFireTrigger, map[string]any{"name": "now", "payload": "for March"})
	require.NotNil(t, out.Task)
	assert.Equal(t, "t-20261121-183000-abcdef", out.Task.ID)
	assert.Equal(t, task.FolderOpen, out.Task.Folder)
	assert.Equal(t, []string{"fire agent:boss now for March"}, *ft.calls)

	reminder := newFakeTriggers()
	url = serve(t, sampleOps, staticResolver{"b": access.Agent("boss")}, WithTriggers(reminder))
	out = structured[fireTriggerOutput](t, connect(t, url, "b"), ToolFireTrigger, map[string]any{"name": "renew"})
	assert.Nil(t, out.Task, "a reminder makes no task")

	isErr, text := toolText(t, cs, ToolFireTrigger, map[string]any{"name": ""})
	assert.True(t, isErr)
	assert.Contains(t, text, "a name is required")
}

func TestATriggerDenialStaysADenial(t *testing.T) {
	ft := newFakeTriggers()
	ft.err = errors.Join(trigger.ErrDenied, errors.New("operator said no"))
	url := serve(t, sampleOps, staticResolver{"b": access.Agent("boss")}, WithTriggers(ft))
	isErr, text := toolText(t, connect(t, url, "b"), ToolFireTrigger, map[string]any{"name": "now"})
	assert.True(t, isErr)
	assert.Contains(t, text, "operator said no")
	isErr, text = toolText(t, connect(t, url, "b"), ToolManageNodeTriggers, map[string]any{"operation": "list"})
	assert.True(t, isErr)
	assert.Contains(t, text, "operator said no")
	assert.True(t, errors.Is(triggerError(ft.err), ErrDenied))
	assert.False(t, errors.Is(triggerError(trigger.ErrInvalid), ErrDenied))
}

func TestTheTriggerActsAreAskedAndTheirToolsPassTheHook(t *testing.T) {
	rules := GateRules(DefaultServerName)
	for _, r := range rules {
		for _, action := range []string{trigger.ActionSetForOperator, trigger.ActionFireForOperator} {
			assert.NotEqual(t, action, r.Tool, "not classified, so it is asked")
		}
	}
	for _, name := range TriggerTools {
		assert.Contains(t, rules, gate.Rule{Tool: "mcp__pao__" + name, Effect: gate.EffectAllow}, name)
	}
}
func (f fakeTriggers) ManageTriggers(context.Context, access.Subject, string, string, string) ([]trigger.Trigger, error) {
	return nil, f.err
}
