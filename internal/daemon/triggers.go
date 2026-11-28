package daemon

import (
	"context"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/trigger"
)

// triggersAPI is the operator's control of triggers (local.TriggersAPI). The
// local channel's token is the operator's, so a trigger made here is the
// operator's, and so are the tasks it fires.
type triggersAPI struct{ e *trigger.Engine }

var _ local.TriggersAPI = triggersAPI{}

func (a triggersAPI) List(context.Context) ([]trigger.Trigger, error) { return a.e.Store.List() }

func (a triggersAPI) Get(_ context.Context, name string) (trigger.Trigger, error) {
	return a.e.Store.Get(name)
}

func (a triggersAPI) Set(_ context.Context, t trigger.Trigger) (trigger.Trigger, error) {
	return a.e.Set(access.Operator, t)
}

func (a triggersAPI) Remove(_ context.Context, name string) error { return a.e.Remove(name) }

func (a triggersAPI) Fire(ctx context.Context, name, payload string) (task.Task, error) {
	return a.e.Fire(ctx, name, payload)
}

func (a triggersAPI) Resume(_ context.Context, name string) (trigger.Trigger, error) {
	return a.e.Resume(name)
}
