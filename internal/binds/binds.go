// Package binds is the standing bindings (ADR-0029 point 8), for a caller
// (#1142): listing, setting and removing them. An agent the caller may not
// reach is answered as one that does not exist (ADR-0012 point 4), and so is
// a destination they do not own: only a destination's owner binds to it, and
// only their own user's agents (ADR-0128 point 3). The chat commands and the
// admin API both call this and check nothing themselves.
package binds

import (
	"context"
	"fmt"
	"strconv"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/reach"
)

// FromRuntime is where every standing binding is set: while the node runs, as
// configuration names no agent (ADR-0146).
const FromRuntime = "runtime"

// Listed is a standing binding and where it was set.
type Listed struct {
	config.Binding
	From string
}

// Set is the node's standing bindings. Its errors are already those an API
// maps to a status.
type Set interface {
	// List is the bindings, of one agent when agent is not empty.
	List(agent string) []Listed
	// Reaches names the channels a binding's output reaches now.
	Reaches(b config.Binding) []string
	Add(b config.Binding) (config.Binding, error)
	Remove(agent, stream, to string) (config.Binding, error)
}

// Service is the standing bindings feature.
type Service struct {
	Agents reach.Agents
	Set    Set
	Owners reach.Owners
}

// reach checks that agent is this node's and c may reach it.
func (s Service) reach(c reach.Caller, agent string) error {
	return s.Agents.Agent(c.Subject(), access.Watch, agent)
}

// steers checks that c owns the destination to.
func (s Service) steers(c reach.Caller, to string) error {
	owner, ok := s.Owners.Destination(to)
	return reach.Steers(c, owner, ok, apitypes.Wrap(apitypes.ErrNotFound, fmt.Errorf("no destination %q that you may bind to", to)))
}

// Bindings lists the bindings of the agents c reaches, of one agent when agent
// is not empty: every one of them for the admin, and for anyone else those to
// destinations they own.
func (s Service) Bindings(_ context.Context, c reach.Caller, agent string) (apitypes.StandingListJSON, error) {
	c = s.Owners.Resolve(c)
	if agent != "" {
		if err := s.reach(c, agent); err != nil {
			return apitypes.StandingListJSON{}, err
		}
	}
	var out apitypes.StandingListJSON
	for _, b := range s.Set.List(agent) {
		if agent == "" && s.reach(c, b.Agent) != nil {
			continue
		}
		if !c.Operator && s.steers(c, b.To) != nil {
			continue
		}
		j := JSON(b.Binding, b.From)
		j.Channels = s.Set.Reaches(b.Binding)
		out.Bindings = append(out.Bindings, j)
	}
	return out, nil
}

// Bind sets a binding for c: of an agent they reach, to a destination they own.
func (s Service) Bind(_ context.Context, c reach.Caller, in apitypes.StandingJSON) (apitypes.StandingJSON, error) {
	if err := s.may(c, in); err != nil {
		return apitypes.StandingJSON{}, err
	}
	level, err := ParseLevel(in.Level)
	if err != nil {
		return apitypes.StandingJSON{}, apitypes.Wrap(apitypes.ErrBadRequest, err)
	}
	b, err := s.Set.Add(config.Binding{Agent: in.Agent, Stream: in.Stream, To: in.To, Level: level, Prefix: in.Prefix})
	if err != nil {
		return apitypes.StandingJSON{}, err
	}
	return JSON(b, FromRuntime), nil
}

// Unbind removes a binding for c: of an agent they reach, to a destination
// they own.
func (s Service) Unbind(_ context.Context, c reach.Caller, in apitypes.StandingJSON) (apitypes.StandingJSON, error) {
	if err := s.may(c, in); err != nil {
		return apitypes.StandingJSON{}, err
	}
	b, err := s.Set.Remove(in.Agent, in.Stream, in.To)
	if err != nil {
		return apitypes.StandingJSON{}, err
	}
	return JSON(b, FromRuntime), nil
}

// may checks that c may set or remove the binding in.
func (s Service) may(c reach.Caller, in apitypes.StandingJSON) error {
	c = s.Owners.Resolve(c)
	if c.Person == "" {
		return reach.ErrNoPerson
	}
	if err := s.reach(c, in.Agent); err != nil {
		return err
	}
	return s.steers(c, in.To)
}

// ParseLevel reads a level as the config does: empty is the node's, else a
// number or "log".
func ParseLevel(s string) (config.BindingLevel, error) {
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

// LevelText writes a level as ParseLevel reads it.
func LevelText(l config.BindingLevel) string {
	switch {
	case l == 0:
		return ""
	case int(l) == core.LevelLog:
		return config.LevelLog
	}
	return strconv.Itoa(int(l))
}

// JSON is a binding as the API shows it.
func JSON(b config.Binding, from string) apitypes.StandingJSON {
	return apitypes.StandingJSON{Agent: b.Agent, Stream: b.Stream, To: b.To, Level: LevelText(b.Level), Prefix: b.Prefix, From: from}
}
