package daemon

import (
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/defaultagent"
	"github.com/yaad-index/personal-agent-orchestrator/internal/reach"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// owners says whose each of the node's channels is (reach.Owners).
type owners = reach.Owners

func ownersOf(cfg *config.Config) owners { return reach.Of(cfg) }

// userIn is the user each agent of reg belongs to: "" for an agent it does not
// hold.
func userIn(reg *registry.Registry) func(agent string) string {
	return func(agent string) string {
		p, _, _ := reg.Lookup(agent)
		return p.User
	}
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
