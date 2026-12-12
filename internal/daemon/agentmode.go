package daemon

import (
	"context"
	"errors"
	"fmt"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// agentModer reads and sets an agent's own permission mode while it runs, from
// the operator's surface alone (ADR-0094 point 6). A configured agent's file
// is rewritten, so a restart keeps the mode; a temporary agent's record is, so
// a restart takes it back with it. The gate reads the mode afresh at each
// call, so a change applies from the agent's next one, and a question already
// pending stays as it was put.
type agentModer struct {
	reg *registry.Registry
	// profiles rewrites a configured agent's file; nil where the node has no
	// agents directory.
	profiles *profileFiles
	// remode keeps a temporary agent's new mode in its record before it
	// applies; nil keeps none.
	remode func(name string, mode core.Mode) error
	// view is the agent's mode as the operator is shown it.
	view func(agent string) (local.AgentModeJSON, bool)
}

func (a agentModer) AgentMode(_ context.Context, name string) (local.AgentModeJSON, error) {
	p, _, ok := a.reg.Lookup(name)
	if !ok {
		return local.AgentModeJSON{}, translated{local.ErrNotFound, fmt.Errorf("no agent %q", name)}
	}
	if p.Node != "" {
		return local.AgentModeJSON{}, translated{local.ErrBadRequest, fmt.Errorf("agent %q runs on node %s; its mode is that node's", name, p.Node)}
	}
	v, _ := a.view(name)
	return v, nil
}

func (a agentModer) SetAgentMode(ctx context.Context, name, mode string) (local.AgentModeJSON, error) {
	m := core.Mode(mode)
	if err := core.CheckMode(m); err != nil || m == "" {
		return local.AgentModeJSON{}, translated{local.ErrBadRequest, fmt.Errorf("mode %q is not one of %s, %s, %s", mode, core.ModeAsk, core.ModeAuto, core.ModePlan)}
	}
	p, _, ok := a.reg.Lookup(name)
	if !ok {
		return local.AgentModeJSON{}, translated{local.ErrNotFound, fmt.Errorf("no agent %q", name)}
	}
	if p.Node != "" {
		return local.AgentModeJSON{}, translated{local.ErrBadRequest, fmt.Errorf("agent %q runs on node %s; set its mode there", name, p.Node)}
	}
	if _, temp := a.reg.TempOf(name); temp {
		if a.remode != nil {
			if err := a.remode(name, m); err != nil {
				return local.AgentModeJSON{}, err
			}
		}
	} else {
		if a.profiles == nil {
			return local.AgentModeJSON{}, translated{local.ErrBadRequest, errors.New("this node has no agents directory to write the change to")}
		}
		if _, err := a.profiles.SetMode(name, m); err != nil {
			if errors.Is(err, local.ErrNotFound) {
				return local.AgentModeJSON{}, translated{local.ErrNotFound, err}
			}
			return local.AgentModeJSON{}, translated{local.ErrBadRequest, err}
		}
	}
	if err := a.reg.SetMode(name, m); err != nil {
		return local.AgentModeJSON{}, translated{local.ErrNotFound, err}
	}
	return a.AgentMode(ctx, name)
}
