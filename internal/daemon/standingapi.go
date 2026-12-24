package daemon

import (
	"context"
	"fmt"
	"strconv"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/command"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mesh/directory"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// standingAPI is the control of the standing bindings (local.StandingAPI): the
// operator surface's, made by the node's owner, and chat's, made by whoever sends
// the command. An agent the caller may not reach is answered as one that does not
// exist (ADR-0012 point 4), and so is a destination they do not own: only a
// destination's owner binds to it, and only their own user's agents (ADR-0128
// point 3). Bindings are set on the node that holds the agent.
type standingAPI struct {
	auth   access.Authorizer
	reg    *registry.Registry
	dir    *directory.Directory
	set    *bindingSet
	owners owners
}

// reach checks that agent is this node's and by may reach it.
func (a standingAPI) reach(by command.By, agent string) error {
	e, remote, err := locateFor(a.auth, subjectOf(by), access.Watch, a.reg, a.dir, agent)
	if err != nil {
		return err
	}
	if remote {
		return translated{local.ErrBadRequest, fmt.Errorf("agent %q is on node %s: set its bindings there", agent, e.Node)}
	}
	return nil
}

// steers checks that by owns the destination to.
func (a standingAPI) steers(by command.By, to string) error {
	owner, ok := a.owners.destination(to)
	return steers(by, owner, ok, translated{local.ErrNotFound, fmt.Errorf("no destination %q that you may bind to", to)})
}

// Bindings lists the bindings at the operator surface.
func (a standingAPI) Bindings(ctx context.Context, agent string) (local.StandingListJSON, error) {
	return a.bindingsBy(ctx, a.owners.operatorSurface(), agent)
}

// bindingsBy lists the bindings of the agents by reaches: every one of them
// for the operator, and for anyone else those to destinations they own.
func (a standingAPI) bindingsBy(_ context.Context, by command.By, agent string) (local.StandingListJSON, error) {
	if agent != "" {
		if err := a.reach(by, agent); err != nil {
			return local.StandingListJSON{}, err
		}
	}
	var out local.StandingListJSON
	for _, b := range a.set.list(agent) {
		if agent == "" && a.reach(by, b.Agent) != nil {
			continue
		}
		if !by.Operator && a.steers(by, b.To) != nil {
			continue
		}
		j := standingJSON(b.Binding, b.From)
		j.Channels = a.set.reaches(b.Binding)
		out.Bindings = append(out.Bindings, j)
	}
	return out, nil
}

// Bind sets a binding at the operator surface.
func (a standingAPI) Bind(ctx context.Context, in local.StandingJSON) (local.StandingJSON, error) {
	return a.bindBy(ctx, a.owners.operatorSurface(), in)
}

// bindBy sets a binding by: of an agent they reach, to a destination they own.
func (a standingAPI) bindBy(_ context.Context, by command.By, in local.StandingJSON) (local.StandingJSON, error) {
	if by.Person == "" {
		return local.StandingJSON{}, errNoPerson
	}
	if err := a.reach(by, in.Agent); err != nil {
		return local.StandingJSON{}, err
	}
	if err := a.steers(by, in.To); err != nil {
		return local.StandingJSON{}, err
	}
	level, err := parseLevel(in.Level)
	if err != nil {
		return local.StandingJSON{}, translated{local.ErrBadRequest, err}
	}
	b, err := a.set.add(config.Binding{Agent: in.Agent, Stream: in.Stream, To: in.To, Level: level, Prefix: in.Prefix})
	if err != nil {
		return local.StandingJSON{}, translate(err)
	}
	return standingJSON(b, bindingFromRuntime), nil
}

// Unbind removes a binding at the operator surface.
func (a standingAPI) Unbind(ctx context.Context, in local.StandingJSON) (local.StandingJSON, error) {
	return a.unbindBy(ctx, a.owners.operatorSurface(), in)
}

// unbindBy removes a binding by: of an agent they reach, to a destination they
// own.
func (a standingAPI) unbindBy(_ context.Context, by command.By, in local.StandingJSON) (local.StandingJSON, error) {
	if by.Person == "" {
		return local.StandingJSON{}, errNoPerson
	}
	if err := a.reach(by, in.Agent); err != nil {
		return local.StandingJSON{}, err
	}
	if err := a.steers(by, in.To); err != nil {
		return local.StandingJSON{}, err
	}
	b, err := a.set.remove(in.Agent, in.Stream, in.To)
	if err != nil {
		return local.StandingJSON{}, translate(err)
	}
	return standingJSON(b, bindingFromRuntime), nil
}

// parseLevel reads a level as the config does: empty is the node's, else a
// number or "log".
func parseLevel(s string) (config.BindingLevel, error) {
	switch s {
	case "":
		return 0, nil
	case config.LevelLog:
		return config.BindingLevel(core.LevelLog), nil
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("level must be a number or %q", config.LevelLog)
	}
	return config.BindingLevel(n), nil
}

// levelText writes a level as parseLevel reads it.
func levelText(l config.BindingLevel) string {
	switch {
	case l == 0:
		return ""
	case int(l) == core.LevelLog:
		return config.LevelLog
	}
	return strconv.Itoa(int(l))
}

func standingJSON(b config.Binding, from string) local.StandingJSON {
	return local.StandingJSON{Agent: b.Agent, Stream: b.Stream, To: b.To, Level: levelText(b.Level), Prefix: b.Prefix, From: from}
}
