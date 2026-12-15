package daemon

import (
	"context"
	"encoding/json"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
)

// SSHTool is how an agent's ssh to a host no tag it carries names is put to
// the operator (ADR-0104 point 6).
const SSHTool = "ssh"

// sshOf gives an agent in auto or skip mode its own ssh (ADR-0104 point 5):
// the hosts its tags name, the node's key and the host keys it trusts, and
// self, the pao binary its ssh reaches the proxy through. A node with no ssh
// key gives none.
func sshOf(o config.Orchestrator, self string) func(core.Profile) *core.SSHReach {
	return func(p core.Profile) *core.SSHReach {
		if o.SSH == nil {
			return nil
		}
		return &core.SSHReach{Hosts: o.SSHHosts(p.Tags), Key: o.SSH.Key, KnownHosts: o.SSHKnownHosts(), Self: self}
	}
}

// askSSH puts an agent's ssh to host to the operator, for this once: the
// proxy keeps an allow for its while (ADR-0104 point 6).
func askSSH(g *gate.Gate) func(ctx context.Context, agent, host string) bool {
	return func(ctx context.Context, agent, host string) bool {
		in, err := json.Marshal(map[string]string{"host": host})
		if err != nil {
			return false
		}
		return g.Confirm(ctx, gate.Request{Agent: agent, Tool: SSHTool, Input: in,
			Note: "ssh to a host no tag it carries names; an allow holds for 30 minutes"}).Allow
	}
}
