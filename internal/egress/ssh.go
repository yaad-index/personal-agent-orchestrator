package egress

import (
	"fmt"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// SSHFor gives an agent in auto or skip mode its own ssh (ADR-0104 point 5,
// ADR-0163): the hosts its tags name, each with its key's name, the host keys
// it trusts, and self, the pao binary its ssh reaches the proxy through. A
// node with no ssh keys gives none.
func SSHFor(orch func() config.Orchestrator, self string) func(core.Profile) *core.SSHReach {
	return func(p core.Profile) *core.SSHReach {
		o := orch()
		if o.SSH == nil || len(o.SSH.Keys) == 0 {
			return nil
		}
		return &core.SSHReach{Hosts: o.SSHHosts(p.Tags), KnownHosts: o.SSHKnownHosts(), Self: self}
	}
}

// sshKey resolves a node ssh key by its name, from the configuration in
// effect, and no other secret: ResolveSecret refuses every ssh key's secret to
// every run, so an agent's own ssh reads it here.
func sshKey(orch func() config.Orchestrator, fromEnv map[string]string) core.SecretResolver {
	return core.SecretResolverFunc(func(name string) ([]byte, error) {
		o := orch()
		secret, ok := o.SSHKeySecret(name)
		if !ok {
			return nil, fmt.Errorf("%q is no ssh key of the node", name)
		}
		return ReadSecret(o, fromEnv)(secret)
	})
}
