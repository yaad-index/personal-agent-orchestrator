package daemon

import (
	"context"
	"errors"
	"fmt"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/route"
	"github.com/yaad-index/personal-agent-orchestrator/internal/temp"
)

// errOneOff is a lifecycle command on a task's one-off, which has end only
// (ADR-0121 point 3): killing it collects its workdir.
var errOneOff = errors.New("a task's one-off")

// oneOffError is that refusal with its own words.
type oneOffError string

func (e oneOffError) Error() string      { return string(e) }
func (oneOffError) Is(target error) bool { return target == errOneOff }

type follower interface{ Stop(name string) }

// lifecycle starts, stops and restarts an agent of this node: a configured
// one, or one the operator launched (ADR-0121 point 3). A task's one-off has
// end only, so it is refused here.
type lifecycle struct {
	restartChat restartChat
	session     func(core.Profile) (string, error)
	router      *route.Router
	plane       core.SessionControl
	reg         *registry.Registry
	follow      follower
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
	if err := refuseOneOff(p.Name, v, "started"); err != nil {
		return err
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
	if err := refuseOneOff(p.Name, v, "stopped"); err != nil {
		return err
	}
	return l.stop(ctx, p)
}

// Restart stops the agent and starts it again.
func (l lifecycle) Restart(ctx context.Context, name string) error {
	p, v, err := l.find(name)
	if err != nil {
		return err
	}
	if err := refuseOneOff(p.Name, v, "restarted"); err != nil {
		return err
	}
	return l.restart(ctx, p)
}

// refuseOneOff refuses a lifecycle command on a task's one-off: it has end
// only, and its home is collected when it ends (ADR-0121 point 3). An agent
// the operator launched is started, stopped and restarted, keeping its
// workdir.
func refuseOneOff(name string, v registry.AgentView, verb string) error {
	if !v.Info.OneOff {
		return nil
	}
	return oneOffError(fmt.Sprintf("%q is a task's one-off: it has end only, with `pao kill` (KillTemp between nodes), which collects its home, so it is not %s here", name, verb))
}

func (l lifecycle) restart(ctx context.Context, p core.Profile) error {
	before := l.restartChat.snapshot(p.Name)
	if err := l.stop(ctx, p); err != nil {
		return fmt.Errorf("restarting %q: stopping it failed, so it was not started again: %w", p.Name, err)
	}
	// Stop installs any pending profile. Internal session restarts also
	// support one-offs, so only public commands check refuseOneOff.
	current, _, err := l.find(p.Name)
	if err == nil {
		_, err = l.router.Ensure(ctx, current)
	}
	if err != nil {
		return fmt.Errorf("restarting %q: it was stopped, then starting it again failed: %w", p.Name, err)
	}
	l.restartChat.post(ctx, p.Name, false, before)
	return nil
}

// restartSession starts a running agent's session again with what it carries
// now, an agent's too, in the working directory it has: nothing of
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
	return l.stopped(p)
}

// stopped updates the node after an explicit stop or a confirmed exit.
func (l lifecycle) stopped(p core.Profile) error {
	if err := l.reg.SetState(p.Name, core.Stopped); err != nil {
		return err
	}
	l.follow.Stop(p.Name)
	return nil
}

func (l lifecycle) stopSharedSession(ctx context.Context, name string) error {
	if err := l.plane.Kill(ctx, core.Profile{Name: name}); err != nil {
		return err
	}
	l.follow.Stop(name)
	if _, _, ok := l.reg.Lookup(name); ok {
		if err := l.reg.SetState(name, core.Stopped); err != nil {
			return err
		}
	}
	return nil
}

func (l lifecycle) resumable(name string) (core.Profile, error) {
	p, state, ok := l.reg.Lookup(name)
	if !ok || state != core.Running || l.session == nil {
		return p, errors.New("resume requires a running agent")
	}
	if v, ok := l.reg.TempOf(name); ok {
		if err := refuseOneOff(name, registry.AgentView{Info: v.Info}, "restarted"); err != nil {
			return p, err
		}
	}
	id, err := l.session(p)
	if err != nil {
		return p, fmt.Errorf("cannot resume %q: %w", name, err)
	}
	if id == "" {
		return p, errors.New("no recorded session")
	}
	p.ResumeID = id
	return p, nil
}

// Resume keeps the follower (including its byte offset) and running profile.
// Pending edits still apply on a normal stop or fresh restart.
func (l lifecycle) Resume(ctx context.Context, name string) error {
	return l.resumeWhen(ctx, name, nil)
}

func (l lifecycle) resumeWhen(ctx context.Context, name string, check func(core.Profile) error) error {
	before := l.restartChat.snapshot(name)
	err := l.router.Relaunch(ctx, name, func() (core.Profile, error) {
		p, err := l.resumable(name)
		if err != nil {
			return p, err
		}
		if check != nil {
			if err := check(p); err != nil {
				return p, err
			}
		}
		if err := l.plane.Kill(ctx, p); err != nil {
			return p, err
		}
		return p, l.reg.SetState(name, core.Stopped)
	})
	if err == nil {
		l.restartChat.post(ctx, name, true, before)
	}
	return err
}
