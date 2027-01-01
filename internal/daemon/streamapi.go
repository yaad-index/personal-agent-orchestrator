package daemon

import (
	"context"
	"fmt"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/command"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// A caller denied access sees the same result as for a missing agent.
func locateFor(auth access.Authorizer, who access.Subject, act access.Action, reg *registry.Registry, name string) error {
	p, _, ok := reg.Lookup(name)
	if !ok || !ownsAgent(who, p.User) || !access.Allowed(auth, who, act, access.AgentResource(name, p.Tags)) {
		return translated{apitypes.ErrNotFound, fmt.Errorf("no agent %q", name)}
	}
	return nil
}

type streamAPI struct {
	auth    access.Authorizer
	streams *streamControl
	watcher *watcher
	owners  owners
}

// SetStream binds an agent's output to a channel for the caller.
func (a streamAPI) SetStream(ctx context.Context, who access.Subject, agent, channel string, level int) error {
	by := command.By{Person: who.Name}
	if who.Kind == access.KindOperator {
		by = a.owners.operatorSurface()
	} else if who.Kind != access.KindPerson {
		return errNoPerson
	}
	return a.setStreamBy(ctx, by, agent, channel, level)
}

// setStreamBy binds an agent's output to a channel, or with an empty channel
// lets it go to every channel again, for by. It is a binding (ADR-0128 point
// 3): by reaches the agent and owns the channel, and the agent belongs to them.
func (a streamAPI) setStreamBy(ctx context.Context, by command.By, agent, channel string, level int) error {
	if by.Person == "" {
		return errNoPerson
	}
	err := locateFor(a.auth, subjectOf(by), access.Watch, a.streams.reg, agent)
	if err != nil {
		return err
	}
	if err := checkStream(by, a.owners, a.streams, agent, channel); err != nil {
		return err
	}
	return translate(a.streams.SetStream(agent, channel, level, subjectOf(by).String()))
}

// checkStream checks that by may bind agent's output to channel on this node, or
// with an empty channel let it go from the one it follows: they own that channel,
// and the agent belongs to them.
func checkStream(by command.By, o owners, sc *streamControl, agent, channel string) error {
	unknown := func(ch string) error { return translated{apitypes.ErrBadRequest, fmt.Errorf("no channel %q", ch)} }
	if channel == "" {
		cur, ok := sc.layer.Bound(agent)
		if !ok {
			return nil
		}
		owner, known := o.channel(cur)
		return steers(by, owner, known, unknown(cur))
	}
	owner, known := o.channel(channel)
	if err := steers(by, owner, known, unknown(channel)); err != nil {
		return err
	}
	p, _, ok := sc.reg.Lookup(agent)
	if !ok {
		return nil // the stream control answers that it has no such agent
	}
	if v, ok := sc.reg.TempOf(agent); ok && v.Info.OneOff {
		if err := sc.taskOutput(p.User, channel); err != nil {
			return translated{apitypes.ErrBadRequest, err}
		}
	}
	return ownAgent(agent, p.User, "channel "+channel, owner)
}

// View controls a stream. A person must also own its bound channel.
func (a streamAPI) View(ctx context.Context, who access.Subject, agent, action string, level, entries int) error {
	if err := locateFor(a.auth, who, access.Watch, a.streams.reg, agent); err != nil {
		return err
	}
	// Bind the viewer here so stream control can detect a subsequent binding change.
	viewer := who.String()
	if who.Kind != access.KindOperator {
		if who.Kind != access.KindPerson {
			return errNoPerson
		}
		cur, ok := a.streams.layer.Bound(agent)
		owner, known := a.owners.channel(cur)
		if err := steers(command.By{Person: who.Name}, owner, ok && known, translated{apitypes.ErrNotFound, fmt.Errorf("agent %q's output follows no channel of yours", agent)}); err != nil {
			return err
		}
	}
	// An operator may control a person's binding. A channel owner may
	// control a binding saved by the operator on their behalf.
	_, bound := a.streams.views.info(agent)
	if saved, err := access.ParseSubject(bound); err == nil && (saved.Kind == access.KindOperator || who.Kind == access.KindOperator && saved.Kind == access.KindPerson) {
		viewer = bound
	}
	switch action {
	case "pause":
		return translate(a.streams.Pause(agent, viewer))
	case "resume":
		return translate(a.streams.Resume(ctx, agent, viewer))
	case "backtrack":
		return translate(a.streams.Backtrack(ctx, agent, viewer, level, entries))
	}
	return translated{apitypes.ErrBadRequest, fmt.Errorf("a view action is pause, resume or backtrack, not %q", action)}
}

// Watch follows the local transcript independently of the bound stream.
func (a streamAPI) Watch(ctx context.Context, who access.Subject, agent string, level, entries int, opened func(), emit func(apitypes.WatchLineJSON) error) error {
	err := locateFor(a.auth, who, access.Watch, a.streams.reg, agent)
	if err != nil {
		return err
	}
	return translate(a.watcher.watch(ctx, who, agent, level, entries, opened, func(l watchLine) error {
		out := apitypes.WatchLineJSON{Text: l.text, History: l.history}
		if !l.time.IsZero() {
			out.Time = l.time.Format(time.RFC3339Nano)
		}
		return emit(out)
	}))
}
