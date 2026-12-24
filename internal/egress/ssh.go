package egress

import (
	"fmt"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// SSHFor gives an agent in auto or skip mode its own ssh (ADR-0104 point 5):
// the hosts its tags name, the node's key and the host keys it trusts, and
// self, the pao binary its ssh reaches the proxy through. A node with no ssh
// key gives none.
func SSHFor(orch func() config.Orchestrator, self string) func(core.Profile) *core.SSHReach {
	return func(p core.Profile) *core.SSHReach {
		o := orch()
		if o.SSH == nil {
			return nil
		}
		return &core.SSHReach{Hosts: o.SSHHosts(p.Tags), Key: o.SSH.Key, KnownHosts: o.SSHKnownHosts(), Self: self}
	}
}

// sshKey resolves the node's ssh key, and no other secret: ResolveSecret
// refuses that key to every run, so an agent's own ssh reads it here.
func sshKey(o config.Orchestrator, fromEnv map[string]string) core.SecretResolver {
	read := ReadSecret(o, fromEnv)
	return core.SecretResolverFunc(func(name string) ([]byte, error) {
		if !o.BoundToSSH(name) {
			return nil, fmt.Errorf("%q is not the node's ssh key", name)
		}
		return read(name)
	})
}
