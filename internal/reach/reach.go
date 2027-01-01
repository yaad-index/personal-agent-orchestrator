// Package reach is who calls a feature and what they may reach (#1142): the
// caller, an admin or a person, and the one decision on each agent, channel and
// destination a feature acts on. Every feature package that chat commands and
// the admin API share asks here, so neither surface holds a check of its own.
package reach

import (
	"errors"
	"fmt"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// Caller is who runs an operation: the person, and whether they act as the
// admin (the operator). What they may reach and which channels are theirs are
// decided from it.
type Caller struct {
	// Person is the person the caller is bound to; empty where none is known,
	// and then nothing that needs one is done.
	Person string
	// Operator is whether the caller acts as the admin.
	Operator bool
	// Node marks the node's own operator surface (the admin API): the admin
	// acting for the node's owner (ADR-0078), whose name a feature fills in
	// from Owners.
	Node bool
}

// Admin is the admin at the node's operator surface, acting for the node's
// owner.
var Admin = Caller{Operator: true, Node: true}

// Person is the named person, not acting as the admin.
func Person(name string) Caller { return Caller{Person: name} }

// Subject is who the access matrix judges the caller as: the operator, or the
// person they are.
func (c Caller) Subject() access.Subject {
	if c.Operator {
		return access.Operator
	}
	return access.Person(c.Person)
}

// ErrNoPerson refuses what only a known person may do to a caller who is none
// (ADR-0128 point 3).
var ErrNoPerson = apitypes.Wrap(apitypes.ErrForbidden, errors.New("pao does not know who is asking, and only a channel's owner binds to it or sets its agent: at the node, set owner in the config"))

// Owns reports whether who is within the ownership boundary of an agent of
// user: the operator always is, a person only for their own agents, and no
// one else.
func Owns(who access.Subject, user string) bool {
	switch who.Kind {
	case access.KindOperator:
		return true
	case access.KindPerson:
		return who.Name != "" && who.Name == user
	}
	return true
}

// Lookup finds an agent of this node by name.
type Lookup func(name string) (core.Profile, core.State, bool)

// Agents decides who reaches which agent of this node: a person only their
// own, and then as the access matrix allows; the admin as the matrix allows
// (ADR-0012, ADR-0078).
type Agents struct {
	Auth   access.Authorizer
	Lookup Lookup
	// Instance tells the agent registered under a name now apart from any
	// other registered under it before or after; nil tells none apart.
	Instance func(name string) (uint64, bool)
}

// Registration is the agent named name if who may do act on it, with the
// registration it was decided for. The instance is taken before the check,
// so if the name is registered again in between, Still refuses it even where
// the check passed on the successor.
func (a Agents) Registration(who access.Subject, act access.Action, name string) (core.Profile, uint64, bool) {
	var instance uint64
	if a.Instance != nil {
		i, ok := a.Instance(name)
		if !ok {
			return core.Profile{}, 0, false
		}
		instance = i
	}
	p, ok := a.Profile(who, act, name)
	return p, instance, ok
}

// Still reports whether the agent named name is still the registration
// instance: what was read of it by name in between is of the agent decided for.
func (a Agents) Still(name string, instance uint64) bool {
	if a.Instance == nil {
		return true
	}
	now, ok := a.Instance(name)
	return ok && now == instance
}

// Profile is the agent named name if who may do act on it. An agent out of
// reach and one that does not exist are the same false (ADR-0012 point 4).
func (a Agents) Profile(who access.Subject, act access.Action, name string) (core.Profile, bool) {
	if a.Lookup == nil {
		return core.Profile{}, false
	}
	p, _, ok := a.Lookup(name)
	if !ok || !Owns(who, p.User) || !access.Allowed(a.Auth, who, act, access.AgentResource(p.Name, p.Tags)) {
		return core.Profile{}, false
	}
	return p, true
}

// Agent checks that who may do act on the agent named name, answering one out
// of reach as one that does not exist.
func (a Agents) Agent(who access.Subject, act access.Action, name string) error {
	if _, ok := a.Profile(who, act, name); !ok {
		return apitypes.Wrap(apitypes.ErrNotFound, fmt.Errorf("no agent %q", name))
	}
	return nil
}

// Owners says whose each of the node's channels is (ADR-0128 point 1): a chat
// channel's owner, and the node's own channel the node's owner's, whom the
// operator acts for (ADR-0078).
type Owners struct {
	Channels []config.Channel
	Node     string
}

// Of is the owners of cfg's channels.
func Of(cfg *config.Config) Owners {
	return Owners{Channels: cfg.Orchestrator.Channels, Node: cfg.Orchestrator.Owner}
}

// Channel is the owner of the channel named name.
func (o Owners) Channel(name string) (string, bool) {
	if name == "local" {
		return o.Node, o.Node != ""
	}
	for _, c := range o.Channels {
		if c.Name == name {
			return c.Owner, c.Owner != ""
		}
	}
	return "", false
}

// Destination is the owner of a binding's destination.
func (o Owners) Destination(to string) (string, bool) {
	d, err := config.ParseDestination(to)
	if err != nil {
		return "", false
	}
	return config.DestinationOwner(d, o.Channels, o.Node)
}

// Resolve is c with the node's owner filled in where c is the node's operator
// surface.
func (o Owners) Resolve(c Caller) Caller {
	if c.Node {
		return Caller{Person: o.Node, Operator: true}
	}
	return c
}

// Steers checks that c owns the channel or destination whose owner is owner,
// ok false for one that belongs to no one. One c does not own is refused as one
// that does not exist, the operator's included (ADR-0128 point 2).
func Steers(c Caller, owner string, ok bool, unknown error) error {
	switch {
	case c.Person == "":
		return ErrNoPerson
	case !ok || owner != c.Person:
		return unknown
	}
	return nil
}

// OwnAgent checks that an agent of user may follow a channel or destination of
// owner: only the owner's own agents (ADR-0128 point 3, ADR-0058 point 9).
func OwnAgent(agent, user, what, owner string) error {
	if user != owner {
		return apitypes.Wrap(apitypes.ErrBadRequest, fmt.Errorf("%s is %s's and agent %q is %s's: it follows only its owner's own agents", what, owner, agent, user))
	}
	return nil
}
