package daemon

import (
	"context"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/adminapi"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/trigger"
)

// triggersAPI delegates creation to the engine. The engine authorizes Set. Other management methods require the operator.
type triggersAPI struct{ e *trigger.Engine }

var _ adminapi.TriggersAPI = triggersAPI{}

// remindOwner sends a reminder to a trigger's owner (ADR-0060 point 6): the
// operator in each operator's private conversation, and an agent through
// where pao tells of that agent, its user's permission channel (ADR-0058
// point 6).
//
// A reminder is a notice at its trigger's level, warn by default (ADR-0148
// point 1): it reaches chat unless the person set their chat level above it,
// and is kept in their operational folder.
func remindOwner(layer *comm.Layer, label func() string) func(ctx context.Context, owner access.Subject, n core.Notice, text string) error {
	return func(ctx context.Context, owner access.Subject, n core.Notice, text string) error {
		text = label() + " " + text
		if owner.Kind == access.KindPerson {
			_, err := layer.NotifyPerson(ctx, owner.Name, core.Message{Sender: core.Pao, Text: text, Notice: &n})
			return err
		}
		if owner.Kind != access.KindAgent {
			return tellOperators(ctx, layer, &n, text)
		}
		n.Agent = owner.Name
		_, err := layer.NotifyAgent(ctx, owner.Name, core.Message{Sender: core.Pao, Text: text, Notice: &n})
		return err
	}
}

// shown is a trigger as the operator is shown it: without its key's hash,
// which is pao's alone.
func shown(t trigger.Trigger) trigger.Trigger {
	t.KeyHash = ""
	return t
}

func (a triggersAPI) List(_ context.Context, who access.Subject) ([]trigger.Trigger, error) {
	if who.Kind != access.KindOperator {
		return nil, trigger.ErrForbidden
	}

	ts, err := a.e.Store.List()
	for i := range ts {
		ts[i] = shown(ts[i])
	}
	return ts, err
}

func (a triggersAPI) Get(_ context.Context, who access.Subject, name string) (trigger.Trigger, error) {
	if who.Kind != access.KindOperator {
		return trigger.Trigger{}, trigger.ErrForbidden
	}

	t, err := a.e.Store.Get(name)
	return shown(t), err
}

func (a triggersAPI) Set(_ context.Context, who access.Subject, t trigger.Trigger) (apitypes.SetTriggerJSON, error) {
	got, key, err := a.e.Set(who, t)
	return apitypes.SetTriggerJSON{Trigger: shown(got), Key: key}, err
}

func (a triggersAPI) RotateKey(_ context.Context, who access.Subject, name string) (string, error) {
	if who.Kind != access.KindOperator {
		return "", trigger.ErrForbidden
	}

	return a.e.RotateKey(name)
}

func (a triggersAPI) Call(ctx context.Context, name, key string, in trigger.FireInput) (task.Task, error) {
	return a.e.FireCall(ctx, name, key, in)
}

func (a triggersAPI) Remove(_ context.Context, who access.Subject, name string) error {
	if who.Kind != access.KindOperator {
		return trigger.ErrForbidden
	}
	return a.e.Remove(name)
}

func (a triggersAPI) Fire(ctx context.Context, who access.Subject, name string, in trigger.FireInput) (task.Task, error) {
	if who.Kind != access.KindOperator {
		return task.Task{}, trigger.ErrForbidden
	}

	return a.e.Fire(ctx, name, in)
}

func (a triggersAPI) Resume(_ context.Context, who access.Subject, name string) (trigger.Trigger, error) {
	if who.Kind != access.KindOperator {
		return trigger.Trigger{}, trigger.ErrForbidden
	}

	t, err := a.e.Resume(name)
	return shown(t), err
}

func (a triggersAPI) Accept(_ context.Context, who access.Subject, name string) (trigger.Trigger, error) {
	if who.Kind != access.KindOperator {
		return trigger.Trigger{}, trigger.ErrForbidden
	}

	t, err := a.e.Accept(name)
	return shown(t), err
}

func (a triggersAPI) Unschedule(_ context.Context, who access.Subject, name string) (trigger.Trigger, error) {
	if who.Kind != access.KindOperator {
		return trigger.Trigger{}, trigger.ErrForbidden
	}

	t, err := a.e.Unschedule(name)
	return shown(t), err
}
