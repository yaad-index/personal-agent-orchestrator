package daemon

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mesh/directory"
	"github.com/yaad-index/personal-agent-orchestrator/internal/tmux"
)

// lifecycleAPI is the operator's start, stop and restart of a configured agent
// (local.LifecycleAPI): an agent of this node is handled here, an agent of another
// node by a command to that node, found by name in the master's directory.
type lifecycleAPI struct {
	auth access.Authorizer
	life lifecycle
	cmds *meshCommands
	dir  *directory.Directory
	// socket is the node's tmux server, where its agents' sessions are.
	socket string
}

// Session says where an agent of this node has its terminal, for the operator
// to attach to: the same access as starting or stopping it. An agent on another
// node is attached to on that node itself, never through this one.
func (a lifecycleAPI) Session(ctx context.Context, name string) (local.AgentSessionJSON, error) {
	e, remote, err := locateForOperator(a.auth, access.Lifecycle, a.life.reg, a.dir, name)
	if err != nil {
		return local.AgentSessionJSON{}, translate(err)
	}
	if remote {
		return local.AgentSessionJSON{}, fmt.Errorf("%w: agent %q runs on node %q: attach to it on that node itself", local.ErrConflict, name, e.Node)
	}
	if !a.life.plane.Alive(ctx, name) {
		return local.AgentSessionJSON{}, fmt.Errorf("%w: agent %q has no session running: start it first", local.ErrConflict, name)
	}
	pane, err := tmux.New(tmux.WithSocket(a.socket)).SessionPane(ctx, name)
	if err != nil {
		return local.AgentSessionJSON{}, fmt.Errorf("%w: cannot identify the original terminal for agent %q", local.ErrConflict, name)
	}
	return local.AgentSessionJSON{Socket: a.socket, Session: tmux.SessionName(name), Pane: pane}, nil
}

// run does the action and logs it if it fails, so a failed start, stop or
// restart is in the node's log and not only in the caller's answer.
func (a lifecycleAPI) run(ctx context.Context, name, action string, local func(context.Context, string) error) error {
	e, remote, err := locateForOperator(a.auth, access.Lifecycle, a.life.reg, a.dir, name)
	if err != nil {
		return err
	}
	if remote {
		err = a.cmds.Lifecycle(ctx, e.Node, name, action)
	} else {
		err = translate(local(ctx, name))
	}
	if err != nil {
		node := e.Node
		if !remote {
			node = "this node"
		}
		slog.Warn("an agent action failed", "agent", name, "action", action, "node", node, "error", err)
	}
	return err
}

func (a lifecycleAPI) Start(ctx context.Context, name string) error {
	return a.run(ctx, name, "start", a.life.Start)
}

func (a lifecycleAPI) Stop(ctx context.Context, name string) error {
	return a.run(ctx, name, "stop", a.life.Stop)
}

func (a lifecycleAPI) Restart(ctx context.Context, name string) error {
	return a.run(ctx, name, "restart", a.life.Restart)
}
