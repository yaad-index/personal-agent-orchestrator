package daemon

import (
	"context"
	"fmt"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// agentModer reads and sets an agent's own permission mode while it runs, from
// the operator's surface alone (ADR-0094 point 6). The agent's record is
// rewritten, so a restart takes it back with it. The gate reads the mode afresh at each
// call, so a change applies from the agent's next one, and a question already
// pending stays as it was put.
type agentModer struct {
	reg *registry.Registry
	// remode keeps an agent's new mode in its record before it
	// applies; nil keeps none.
	remode func(name string, mode core.Mode) error
	// view is the agent's mode as the operator is shown it.
	view func(agent string) (apitypes.AgentModeJSON, bool)
}

func (a agentModer) AgentMode(_ context.Context, name string) (apitypes.AgentModeJSON, error) {
	if _, _, ok := a.reg.Lookup(name); !ok {
		return apitypes.AgentModeJSON{}, translated{apitypes.ErrNotFound, fmt.Errorf("no agent %q", name)}
	}
	v, _ := a.view(name)
	return v, nil
}

func (a agentModer) SetAgentMode(ctx context.Context, name, mode string) (apitypes.AgentModeJSON, error) {
	m := core.Mode(mode)
	if err := core.CheckMode(m); err != nil || m == "" {
		return apitypes.AgentModeJSON{}, translated{apitypes.ErrBadRequest, fmt.Errorf("mode %q is not one of %s", mode, core.ModeNames)}
	}
	if _, _, ok := a.reg.Lookup(name); !ok {
		return apitypes.AgentModeJSON{}, translated{apitypes.ErrNotFound, fmt.Errorf("no agent %q", name)}
	}
	if a.remode != nil {
		if err := a.remode(name, m); err != nil {
			return apitypes.AgentModeJSON{}, err
		}
	}
	if err := a.reg.SetMode(name, m); err != nil {
		return apitypes.AgentModeJSON{}, translated{apitypes.ErrNotFound, err}
	}
	return a.AgentMode(ctx, name)
}
