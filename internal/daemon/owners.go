package daemon

import (
	"errors"
	"fmt"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/defaultagent"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/command"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// owners says whose each of the node's channels is (ADR-0128 point 1): a chat
// channel's owner, and the node's own channel the node's owner's, whom the
// operator acts for (ADR-0078).
type owners struct {
	channels []config.Channel
	node     string
}

func ownersOf(cfg *config.Config) owners {
	return owners{channels: cfg.Orchestrator.Channels, node: cfg.Orchestrator.Owner}
}

// channel is the owner of the channel named name.
func (o owners) channel(name string) (string, bool) {
	if name == "local" {
		return o.node, o.node != ""
	}
	for _, c := range o.channels {
		if c.Name == name {
			return c.Owner, c.Owner != ""
		}
	}
	return "", false
}

// destination is the owner of a binding's destination.
func (o owners) destination(to string) (string, bool) {
	d, err := config.ParseDestination(to)
	if err != nil {
		return "", false
	}
	return config.DestinationOwner(d, o.channels, o.node)
}

// userIn is the user each agent of reg belongs to: "" for an agent it does not
// hold.
func userIn(reg *registry.Registry) func(agent string) string {
	return func(agent string) string {
		p, _, _ := reg.Lookup(agent)
		return p.User
	}
}

// operatorSurface is who a request at the node's operator surface is made by:
// the operator, acting for the node's owner (ADR-0078).
func (o owners) operatorSurface() command.By {
	return command.By{Person: o.node, Operator: true}
}

// errNoPerson refuses what only a known person may do to a caller who is none
// (ADR-0128 point 3).
var errNoPerson = translated{apitypes.ErrForbidden, errors.New("pao does not know who is asking, and only a channel's owner binds to it or sets its agent: at the node, set owner in the config")}

// subjectOf is who the access matrix judges a caller as: the operator, or the
// person they are.
func subjectOf(by command.By) access.Subject {
	if by.Operator {
		return access.Operator
	}
	return access.Person(by.Person)
}

// steers checks that by owns the channel or destination whose owner is owner,
// ok false for one that belongs to no one. One by does not own is refused as one
// that does not exist, the operator's included (ADR-0128 point 2).
func steers(by command.By, owner string, ok bool, unknown error) error {
	switch {
	case by.Person == "":
		return errNoPerson
	case !ok || owner != by.Person:
		return unknown
	}
	return nil
}

// ownAgent checks that an agent of user may follow a channel or destination of
// owner: only the owner's own agents (ADR-0128 point 3, ADR-0058 point 9).
func ownAgent(agent, user, what, owner string) error {
	if user != owner {
		return translated{apitypes.ErrBadRequest, fmt.Errorf("%s is %s's and agent %q is %s's: it follows only its owner's own agents", what, owner, agent, user)}
	}
	return nil
}

// clearFormerOwners clears what a channel's former owner bound to it, once a
// claim gave it another owner: the standing bindings it breaks, the streams to
// it and its default agents (ADR-0128 point 3).
func clearFormerOwners(standing *bindingSet, streams *streamControl, defaults *defaultagent.Store) func(was config.Channel, owner string) error {
	return func(was config.Channel, owner string) error {
		if err := standing.clearChannel(was, owner); err != nil {
			return err
		}
		if err := streams.clearChannel(was.Name, owner); err != nil {
			return err
		}
		return clearChannelDefaults(defaults, was, owner, userIn(streams.reg))
	}
}

// ownsAgent adds the person ownership boundary to the existing access matrix.
func ownsAgent(who access.Subject, user string) bool {
	return who.Kind != access.KindPerson || (who.Name != "" && who.Name == user)
}
