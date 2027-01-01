package daemon

import (
	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/binds"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/reach"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// standingBackend is the node's standing bindings the standing feature drives
// (binds.Set), its errors translated for the API.
type standingBackend struct{ set *bindingSet }

var _ binds.Set = standingBackend{}

func newStandingAPI(auth access.Authorizer, reg *registry.Registry, set *bindingSet, o owners) binds.Service {
	return binds.Service{Agents: reach.Agents{Auth: auth, Lookup: reg.Lookup}, Set: standingBackend{set: set}, Owners: o}
}

func (b standingBackend) List(agent string) []binds.Listed { return b.set.list(agent) }

func (b standingBackend) Reaches(c config.Binding) []string { return b.set.reaches(c) }

func (b standingBackend) Add(c config.Binding) (config.Binding, error) {
	out, err := b.set.add(c)
	return out, translate(err)
}

func (b standingBackend) Remove(agent, stream, to string) (config.Binding, error) {
	out, err := b.set.remove(agent, stream, to)
	return out, translate(err)
}
