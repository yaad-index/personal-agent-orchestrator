package daemon

import (
	"context"
	"fmt"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/command"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mesh/directory"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// streamAPI is the operator's stream and view control (local.StreamAPI): an agent of
// this node is handled here, an agent of another node by a command to that node,
// found by name in the master's directory.
type streamAPI struct {
	auth    access.Authorizer
	streams *streamControl
	cmds    *meshCommands
	dir     *directory.Directory
	watcher *watcher
	owners  owners
}

// locateAgent finds who holds an agent: this node (remote false), or another node of
// the mesh, by the master's directory. A name nobody holds is a not found, never a
// fall back to this node.
func locateAgent(reg *registry.Registry, dir *directory.Directory, name string) (e directory.Entry, remote bool, err error) {
	if _, _, ok := reg.Lookup(name); ok {
		return directory.Entry{}, false, nil
	}
	if dir != nil {
		if e, found := dir.Lookup(name); found {
			return e, true, nil
		}
	}
	return directory.Entry{}, false, noAgent(dir, name)
}

func noAgent(dir *directory.Directory, name string) error {
	where := ""
	if dir != nil {
		where = " in the mesh"
	}
	return translated{local.ErrNotFound, fmt.Errorf("no agent %q%s", name, where)}
}

// locateForOperator is locateAgent for an operator request: an agent the operator
// may not reach is answered exactly as one nobody holds (ADR-0012 point 4).
func locateForOperator(auth access.Authorizer, act access.Action, reg *registry.Registry, dir *directory.Directory, name string) (directory.Entry, bool, error) {
	return locateFor(auth, access.Operator, act, reg, dir, name)
}

// locateFor is locateAgent for a request from who: an agent who may not reach is
// answered exactly as one nobody holds (ADR-0012 point 4).
func locateFor(auth access.Authorizer, who access.Subject, act access.Action, reg *registry.Registry, dir *directory.Directory, name string) (directory.Entry, bool, error) {
	e, remote, err := locateAgent(reg, dir, name)
	if err != nil {
		return e, remote, err
	}
	var tags []string
	if remote {
		tags = e.Agent.GetTags()
	} else {
		p, _, _ := reg.Lookup(name)
		tags = p.Tags
	}
	if !access.Allowed(auth, who, act, access.AgentResource(name, tags)) {
		return directory.Entry{}, false, noAgent(dir, name)
	}
	return e, remote, nil
}

func (a streamAPI) remote(name string) (directory.Entry, bool, error) {
	return locateForOperator(a.auth, access.Watch, a.streams.reg, a.dir, name)
}

// SetStream binds an agent's output to a channel at the operator surface.
func (a streamAPI) SetStream(ctx context.Context, agent, channel string, level int) error {
	return a.setStreamBy(ctx, a.owners.operatorSurface(), agent, channel, level)
}

// setStreamBy binds an agent's output to a channel, or with an empty channel
// lets it go to every channel again, for by. It is a binding (ADR-0128 point
// 3): by reaches the agent and owns the channel, and the agent is their own
// user's. An agent of another node is bound there, where its channels are and
// are judged: only the operator surface asks that node, which acts for its own
// owner as this one does for its. The node judges the binding as by's person,
// on its own channels, so the master's owner binds there only what they could
// bind at that node.
func (a streamAPI) setStreamBy(ctx context.Context, by command.By, agent, channel string, level int) error {
	if by.Person == "" {
		return errNoPerson
	}
	e, isRemote, err := locateFor(a.auth, subjectOf(by), access.Watch, a.streams.reg, a.dir, agent)
	if err != nil {
		return err
	}
	if isRemote {
		if by != a.owners.operatorSurface() {
			return translated{local.ErrBadRequest, fmt.Errorf("agent %q is on node %s: bind its output there", agent, e.Node)}
		}
		return a.cmds.SetStream(ctx, e.Node, by.Person, agent, channel, level)
	}
	if err := checkStream(by, a.owners, a.streams, agent, channel); err != nil {
		return err
	}
	return translate(a.streams.SetStream(agent, channel, level, operatorViewer))
}

// checkStream checks that by may bind agent's output to channel on this node, or
// with an empty channel let it go from the one it follows: they own that channel,
// and the agent is their own user's.
func checkStream(by command.By, o owners, sc *streamControl, agent, channel string) error {
	unknown := func(ch string) error { return translated{local.ErrBadRequest, fmt.Errorf("no channel %q", ch)} }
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
	return ownAgent(agent, p.User, "channel "+channel, owner)
}

// viewBy pauses or resumes an agent's view for by. The operator controls every
// view of the agents they reach; anyone else the view of an agent they reach
// whose output follows a channel they own (ADR-0128 point 2).
func (a streamAPI) viewBy(ctx context.Context, by command.By, agent, action string) error {
	if by.Operator {
		return a.View(ctx, agent, action, 0, 0)
	}
	if by.Person == "" {
		return errNoPerson
	}
	if _, isRemote, err := locateFor(a.auth, subjectOf(by), access.Watch, a.streams.reg, a.dir, agent); err != nil || isRemote {
		return noAgent(a.dir, agent)
	}
	cur, ok := a.streams.layer.Bound(agent)
	owner, known := a.owners.channel(cur)
	if err := steers(by, owner, ok && known, translated{local.ErrNotFound, fmt.Errorf("agent %q's output follows no channel of yours", agent)}); err != nil {
		return err
	}
	return a.localView(ctx, agent, action, 0, 0)
}

func (a streamAPI) View(ctx context.Context, agent, action string, level, entries int) error {
	e, isRemote, err := a.remote(agent)
	if err != nil {
		return err
	}
	if isRemote {
		return a.cmds.View(ctx, e.Node, agent, action, level, entries)
	}
	return a.localView(ctx, agent, action, level, entries)
}

// localView runs a view action on an agent of this node, whose caller was
// already judged.
func (a streamAPI) localView(ctx context.Context, agent, action string, level, entries int) error {
	switch action {
	case "pause":
		return translate(a.streams.Pause(agent, operatorViewer))
	case "resume":
		return translate(a.streams.Resume(ctx, agent, operatorViewer))
	case "backtrack":
		return translate(a.streams.Backtrack(ctx, agent, operatorViewer, level, entries))
	}
	return translated{local.ErrBadRequest, fmt.Errorf("a view action is pause, resume or backtrack, not %q", action)}
}

// Watch shows the operator an agent's output on demand (ADR-0018): an agent of this
// node from its transcript, an agent of another node by a watch on that node.
func (a streamAPI) Watch(ctx context.Context, agent string, level, entries int, opened func(), emit func(local.WatchLineJSON) error) error {
	e, isRemote, err := a.remote(agent)
	if err != nil {
		return err
	}
	if isRemote {
		return a.cmds.Watch(ctx, e.Node, agent, level, entries, opened, emit)
	}
	return translate(a.watcher.watch(ctx, access.Operator, agent, level, entries, opened, func(l watchLine) error {
		out := local.WatchLineJSON{Text: l.text, History: l.history}
		if !l.time.IsZero() {
			out.Time = l.time.Format(time.RFC3339Nano)
		}
		return emit(out)
	}))
}
