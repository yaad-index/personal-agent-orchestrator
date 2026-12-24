package daemon

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/tmux"
)

// lifecycleAPI is the operator's start, stop and restart of a configured agent.
type lifecycleAPI struct {
	auth access.Authorizer
	life lifecycle
	// socket is the node's tmux server, where its agents' sessions are.
	socket string
}

// Session locates the terminal the operator can attach to.
func (a lifecycleAPI) Session(ctx context.Context, name string) (local.AgentSessionJSON, error) {
	err := locateFor(a.auth, access.Operator, access.Lifecycle, a.life.reg, name)
	if err != nil {
		return local.AgentSessionJSON{}, translate(err)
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
	err := locateFor(a.auth, access.Operator, access.Lifecycle, a.life.reg, name)
	if err != nil {
		return err
	}
	err = translate(local(ctx, name))
	if err != nil {
		slog.Warn("an agent action failed", "agent", name, "action", action, "error", err)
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
