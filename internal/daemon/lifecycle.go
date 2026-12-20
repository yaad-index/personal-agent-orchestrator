package daemon

import (
	"context"
	"errors"
	"fmt"

	"github.com/yaad-index/personal-agent-orchestrator/internal/control"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/route"
	"github.com/yaad-index/personal-agent-orchestrator/internal/temp"
)

// errTemporaryAgent is a lifecycle command on a temporary agent that only the
// temporary-agent commands may run: killing one destroys its workdir.
var errTemporaryAgent = errors.New("a temporary agent")

// temporaryAgentError is that refusal with its own words.
type temporaryAgentError string

func (e temporaryAgentError) Error() string      { return string(e) }
func (temporaryAgentError) Is(target error) bool { return target == errTemporaryAgent }

// lifecycle starts, stops and restarts a configured agent of this node. The
// operator's local routes and the master's commands to a node both come here.
type lifecycle struct {
	router *route.Router
	plane  *control.Plane
	reg    *registry.Registry
	follow follower
	// profiles hands over a profile saved while the agent ran; nil where the
	// node's profiles are not managed.
	profiles *profileFiles
}

func (l lifecycle) find(name string) (core.Profile, registry.AgentView, error) {
	for _, a := range l.reg.All() {
		if a.Profile.Name == name {
			return a.Profile, a, nil
		}
	}
	return core.Profile{}, registry.AgentView{}, fmt.Errorf("%w: no agent %q on this node", temp.ErrNotFound, name)
}

// Start brings the agent up if it is not running. An agent that does not become
// ready is returned with a readiness error and stays, as for a first message.
func (l lifecycle) Start(ctx context.Context, name string) error {
	p, v, err := l.find(name)
	if err != nil {
		return err
	}
	if v.Temp != nil {
		return temporaryAgentError(fmt.Sprintf("%q is a temporary agent: it is started by spawning it, which provisions its workdir and harvest, so it is not started here", p.Name))
	}
	_, err = l.router.Ensure(ctx, p)
	return err
}

// Stop ends the agent's session and marks it stopped. It keeps its place and starts
// again with the next message.
func (l lifecycle) Stop(ctx context.Context, name string) error {
	p, v, err := l.find(name)
	if err != nil {
		return err
	}
	if v.Temp != nil {
		return temporaryAgentError(fmt.Sprintf("%q is a temporary agent: kill it with `pao kill` (KillTemp between nodes), which harvests its outputs first", p.Name))
	}
	return l.stop(ctx, p)
}

// Restart stops the agent and starts it again.
func (l lifecycle) Restart(ctx context.Context, name string) error {
	p, v, err := l.find(name)
	if err != nil {
		return err
	}
	if v.Temp != nil {
		return temporaryAgentError(fmt.Sprintf("%q is a temporary agent: killing it destroys its workdir, so it is not restarted", p.Name))
	}
	return l.restart(ctx, p)
}

func (l lifecycle) restart(ctx context.Context, p core.Profile) error {
	if err := l.stop(ctx, p); err != nil {
		return fmt.Errorf("restarting %q: stopping it failed, so it was not started again: %w", p.Name, err)
	}
	if _, err := l.router.Ensure(ctx, p); err != nil {
		return fmt.Errorf("restarting %q: it was stopped, then starting it again failed: %w", p.Name, err)
	}
	return nil
}

// restartSession starts a running agent's session again with what it carries
// now, a temporary agent's too, in the working directory it has: nothing of
// it is removed, only its session is new. An agent with no session is left as
// it is.
func (l lifecycle) restartSession(ctx context.Context, name string) error {
	p, _, err := l.find(name)
	if err != nil || !l.plane.Alive(ctx, name) {
		return err
	}
	return l.restart(ctx, p)
}

func (l lifecycle) stop(ctx context.Context, p core.Profile) error {
	if err := l.plane.Kill(ctx, p); err != nil {
		return err
	}
	if err := l.reg.SetState(p.Name, core.Stopped); err != nil {
		return err
	}
	l.follow.Stop(p.Name)
	// A profile saved while the agent ran takes effect now that it has
	// stopped, so its next start uses it.
	if l.profiles != nil {
		if next, ok := l.profiles.takePending(p.Name); ok {
			if err := l.reg.Replace(next); err != nil {
				return fmt.Errorf("apply the saved profile of %q: %w", p.Name, err)
			}
		}
	}
	return nil
}
