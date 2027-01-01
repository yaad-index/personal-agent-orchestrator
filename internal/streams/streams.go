// Package streams is where an agent's output is shown, for a caller (#1142):
// which channel it follows, pausing, resuming and backtracking its view, and
// watching its transcript. The caller's reach is decided here, once, so the
// chat commands and the admin API both call this and check nothing themselves.
package streams

import (
	"context"
	"fmt"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/reach"
)

// Control is the node's stream mechanism. Its errors are already those an API
// maps to a status.
type Control interface {
	// Bound is the channel the agent's output follows, if any.
	Bound(agent string) (string, bool)
	// OneOffOutput checks that a one-off agent of user may send its output to
	// channel; nil for an agent that is no one-off.
	OneOffOutput(agent, user, channel string) error
	// Instance tells the agent registered as agent now apart from any other
	// registered under the same name before or after it.
	Instance(agent string) (uint64, bool)
	// SetStream binds the agent's output to channel at level for by, or with
	// an empty channel lets it go to every channel again. It changes nothing
	// unless the agent is still the instance given, so a binding decided for
	// one agent never lands on its successor under the same name.
	SetStream(agent string, instance uint64, channel string, level int, by string) error
	// ViewedBy is who saved the agent's current view binding.
	ViewedBy(agent string) string
	// Pause, Resume and Backtrack act on the agent's view for viewer. Like
	// SetStream, each changes nothing unless the agent is still the instance
	// given, checked as the view is selected.
	Pause(agent string, instance uint64, viewer string) error
	Resume(ctx context.Context, agent string, instance uint64, viewer string) error
	Backtrack(ctx context.Context, agent string, instance uint64, viewer string, level, entries int) error
	// Watch follows the transcript of agent p for who: the agent the caller
	// was found to reach, not whichever holds its name by then.
	Watch(ctx context.Context, who access.Subject, p core.Profile, level, entries int, opened func(), emit func(apitypes.WatchLineJSON) error) error
}

// Service is the stream feature.
type Service struct {
	Agents  reach.Agents
	Control Control
	Owners  reach.Owners
}

// SetStream binds an agent's output to a channel, or with an empty channel
// lets it go to every channel again, for c. It is a binding (ADR-0128 point
// 3): c reaches the agent and owns the channel, and the agent belongs to them.
func (s Service) SetStream(_ context.Context, c reach.Caller, agent, channel string, level int) error {
	c = s.Owners.Resolve(c)
	if c.Person == "" {
		return reach.ErrNoPerson
	}
	missing := apitypes.Wrap(apitypes.ErrNotFound, fmt.Errorf("no agent %q", agent))
	// The instance is taken before the agent is checked: if the name is
	// registered again in between, the check may pass on the successor, but
	// the binding is then refused, as the instance no longer matches.
	instance, ok := s.Control.Instance(agent)
	if !ok {
		return missing
	}
	p, ok := s.Agents.Profile(c.Subject(), access.Watch, agent)
	if !ok {
		return missing
	}
	if err := s.check(c, agent, p.User, channel); err != nil {
		return err
	}
	return s.Control.SetStream(agent, instance, channel, level, c.Subject().String())
}

// check checks that c may bind the output of agent, of user, to channel, or
// with an empty channel let it go from the one it follows: they own that
// channel, and the agent belongs to them.
func (s Service) check(c reach.Caller, agent, user, channel string) error {
	unknown := func(ch string) error { return apitypes.Wrap(apitypes.ErrBadRequest, fmt.Errorf("no channel %q", ch)) }
	if channel == "" {
		cur, ok := s.Control.Bound(agent)
		if !ok {
			return nil
		}
		owner, known := s.Owners.Channel(cur)
		return reach.Steers(c, owner, known, unknown(cur))
	}
	owner, known := s.Owners.Channel(channel)
	if err := reach.Steers(c, owner, known, unknown(channel)); err != nil {
		return err
	}
	if err := s.Control.OneOffOutput(agent, user, channel); err != nil {
		return apitypes.Wrap(apitypes.ErrBadRequest, err)
	}
	return reach.OwnAgent(agent, user, "channel "+channel, owner)
}

// View pauses, resumes or backtracks an agent's view for c. A person must also
// own the channel it is bound to.
func (s Service) View(ctx context.Context, c reach.Caller, agent, action string, level, entries int) error {
	who := c.Subject()
	// As for SetStream, the instance is taken before the agent is checked, so
	// an action decided for this agent is refused on a successor by its name.
	instance, ok := s.Control.Instance(agent)
	if !ok {
		return apitypes.Wrap(apitypes.ErrNotFound, fmt.Errorf("no agent %q", agent))
	}
	if err := s.Agents.Agent(who, access.Watch, agent); err != nil {
		return err
	}
	// Bind the viewer here so stream control can detect a subsequent binding change.
	viewer := who.String()
	if who.Kind != access.KindOperator {
		if who.Name == "" {
			return reach.ErrNoPerson
		}
		cur, ok := s.Control.Bound(agent)
		owner, known := s.Owners.Channel(cur)
		if err := reach.Steers(reach.Person(who.Name), owner, ok && known, apitypes.Wrap(apitypes.ErrNotFound, fmt.Errorf("agent %q's output follows no channel of yours", agent))); err != nil {
			return err
		}
	}
	// An operator may control a person's binding. A channel owner may
	// control a binding saved by the operator on their behalf.
	bound := s.Control.ViewedBy(agent)
	if saved, err := access.ParseSubject(bound); err == nil && (saved.Kind == access.KindOperator || who.Kind == access.KindOperator && saved.Kind == access.KindPerson) {
		viewer = bound
	}
	switch action {
	case "pause":
		return s.Control.Pause(agent, instance, viewer)
	case "resume":
		return s.Control.Resume(ctx, agent, instance, viewer)
	case "backtrack":
		return s.Control.Backtrack(ctx, agent, instance, viewer, level, entries)
	}
	return apitypes.Wrap(apitypes.ErrBadRequest, fmt.Errorf("a view action is pause, resume or backtrack, not %q", action))
}

// Watch follows an agent's transcript for c, apart from the bound stream.
func (s Service) Watch(ctx context.Context, c reach.Caller, agent string, level, entries int, opened func(), emit func(apitypes.WatchLineJSON) error) error {
	who := c.Subject()
	p, ok := s.Agents.Profile(who, access.Watch, agent)
	if !ok {
		return apitypes.Wrap(apitypes.ErrNotFound, fmt.Errorf("no agent %q", agent))
	}
	return s.Control.Watch(ctx, who, p, level, entries, opened, emit)
}
