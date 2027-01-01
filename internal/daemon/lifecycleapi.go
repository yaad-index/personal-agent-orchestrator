package daemon

import (
	"context"
	"fmt"
	"log/slog"
	"sync"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/tmux"
)

// lifecycleAPI is an authorized caller's start, stop and restart of an agent.
type lifecycleAPI struct {
	starts *startTracker
	auth   access.Authorizer
	life   lifecycle
	// socket is the node's tmux server, where its agents' sessions are.
	socket string
}

// Session locates the terminal the operator can attach to.
func (a lifecycleAPI) Session(ctx context.Context, who access.Subject, name string) (apitypes.AgentSessionJSON, error) {
	if who.Kind == access.KindPerson {
		return apitypes.AgentSessionJSON{}, apitypes.ErrNotFound
	}
	err := locateFor(a.auth, who, access.Lifecycle, a.life.reg, name)
	if err != nil {
		return apitypes.AgentSessionJSON{}, translate(err)
	}
	if !a.life.plane.Alive(ctx, name) {
		return apitypes.AgentSessionJSON{}, fmt.Errorf("%w: agent %q has no session running: start it first", apitypes.ErrConflict, name)
	}
	pane, err := tmux.New(tmux.WithSocket(a.socket)).SessionPane(ctx, name)
	if err != nil {
		return apitypes.AgentSessionJSON{}, fmt.Errorf("%w: cannot identify the original terminal for agent %q", apitypes.ErrConflict, name)
	}
	return apitypes.AgentSessionJSON{Socket: a.socket, Session: tmux.SessionName(name), Pane: pane}, nil
}

// run does the action and logs it if it fails, so a failed start, stop or
// restart is in the node's log and not only in the caller's answer.
func (a lifecycleAPI) run(ctx context.Context, who access.Subject, name, action string, local func(context.Context, string) error) error {
	err := locateFor(a.auth, who, access.Lifecycle, a.life.reg, name)
	if err != nil {
		return err
	}
	err = translate(local(ctx, name))
	if err != nil {
		slog.Warn("an agent action failed", "agent", name, "action", action, "error", err)
	}
	return err
}

func (a lifecycleAPI) Start(ctx context.Context, who access.Subject, name string) error {
	return a.run(ctx, who, name, "start", a.life.Start)
}

func (a lifecycleAPI) Stop(ctx context.Context, who access.Subject, name string) error {
	err := a.run(ctx, who, name, "stop", a.life.Stop)
	if err == nil && a.starts != nil {
		a.starts.mu.Lock()
		delete(a.starts.entries, name)
		a.starts.mu.Unlock()
	}
	return err
}

func (a lifecycleAPI) Restart(ctx context.Context, who access.Subject, name string) error {
	return a.run(ctx, who, name, "restart", a.life.Restart)
}

// Browser starts outlive the POST, but never the node. Keep the synchronous
// lifecycle for clients that want the final launch result.
type startTracker struct {
	hookReview func(context.Context, string, string) bool
	ctx        context.Context
	mu         sync.Mutex
	entries    map[string]*startResult
}

type startResult struct {
	done    bool
	problem string
}

func (a lifecycleAPI) StartAsync(who access.Subject, name string) error {
	if err := locateFor(a.auth, who, access.Lifecycle, a.life.reg, name); err != nil {
		return translate(err)
	}
	p, v, err := a.life.find(name)
	if err != nil {
		return translate(err)
	}
	if err := refuseOneOff(p.Name, v, "started"); err != nil {
		return translate(err)
	}
	s := a.starts
	s.mu.Lock()
	defer s.mu.Unlock()
	if prev := s.entries[name]; prev != nil && !prev.done {
		return nil
	}
	result := new(startResult)
	s.entries[name] = result
	go func() {
		err := a.Start(s.ctx, who, name)
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.entries[name] != result {
			return
		}
		if err == nil {
			delete(s.entries, name)
			return
		}
		result.done = true
		result.problem = err.Error()
	}()
	return nil
}

func (a lifecycleAPI) withStarts(view func() apitypes.NodeJSON) func() apitypes.NodeJSON {
	return func() apitypes.NodeJSON {
		s := a.starts
		s.mu.Lock()
		type snapshot struct {
			startResult
			entry *startResult
		}
		pending := make(map[string]snapshot, len(s.entries))
		for name, r := range s.entries {
			pending[name] = snapshot{*r, r}
		}
		s.mu.Unlock()
		out := view()
		for i := range out.Agents {
			agent := &out.Agents[i]
			if a.life.session != nil && agent.State == "running" {
				_, err := a.life.resumable(agent.Name)
				agent.CanResume = err == nil
			}
			r, ok := pending[agent.Name]
			if !ok {
				continue
			}
			if agent.State == "running" {
				// A successful start supersedes an earlier failure, but a
				// new attempt may have replaced it while view was reading.
				if r.done {
					s.mu.Lock()
					if s.entries[agent.Name] == r.entry {
						delete(s.entries, agent.Name)
					}
					s.mu.Unlock()
				}
				continue
			}
			agent.Starting = !r.done
			agent.StartError = r.problem
			agent.SessionPending = a.life.plane.Alive(s.ctx, agent.Name)
			if agent.SessionPending && s.hookReview != nil {
				agent.HookReview = s.hookReview(s.ctx, agent.Backend, agent.Name)
			}
		}
		return out
	}
}

func (a lifecycleAPI) Resume(ctx context.Context, who access.Subject, name string) error {
	return a.run(ctx, who, name, "resume", a.life.Resume)
}
