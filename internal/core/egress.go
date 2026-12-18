package core

import "context"

// SecretResolver resolves a secret reference to its value at run time, so the
// value never lives in a task file or on a channel (ADR-0037 point 3). It is
// the Secrets plane of ADR-0039. An error never carries the value.
type SecretResolver interface {
	Resolve(name string) ([]byte, error)
}

// SecretResolverFunc adapts a function to SecretResolver.
type SecretResolverFunc func(name string) ([]byte, error)

// Resolve calls f.
func (f SecretResolverFunc) Resolve(name string) ([]byte, error) { return f(name) }

// EgressProfile is a profile's part of an egress policy (ADR-0049 point 4).
type EgressProfile struct {
	// Pass lists the hosts the agent reaches untouched, such as its backend's
	// own API.
	Pass []string `yaml:"pass"`
}

// EgressPolicy is everything an agent's outbound traffic may reach. A host on
// neither list is refused.
type EgressPolicy struct {
	// Pass lists hosts reached through an untouched tunnel: the connection is
	// not intercepted and no credential is put into it.
	Pass []string
	// Inject lists the credentials put into the agent's calls on its behalf.
	Inject []InjectRule
	// SSH, when set, carries the agent's ssh (ADR-0104 point 5).
	SSH *SSHReach
	// Open, for an agent that is not confined, reaches every host the policy
	// does not intercept, at any port, and is served on loopback: only the
	// agent's https is sent through it, and only a call carrying a
	// placeholder is touched (ADR-0109).
	Open bool
}

// SSHReach is the ssh an agent's proxy carries: to the hosts its tags name,
// and to another host on port 22 the operator allows (point 6), with the
// node's key served on an agent socket and its host keys.
type SSHReach struct {
	// Hosts are the hosts it reaches unasked, each address:port.
	Hosts []string
	// Key names the secret holding the private key the agent connects with.
	Key string
	// KnownHosts are the host key lines it trusts, in known_hosts form.
	KnownHosts string
	// Self is the pao binary the agent's ssh runs to reach the proxy.
	Self string
}

// InjectRule puts one secret into the agent's calls to the hosts it names.
// The agent is given only a placeholder, in the variable Env; the placeholder
// is replaced by the secret's value in a request header on its way to one of
// Hosts, and an echo of the value in a response is put back to the
// placeholder.
type InjectRule struct {
	Secret string
	Hosts  []string
	Env    string
	// Tags, when set, are the tags one of which the agent must carry, at
	// the moment of each request, for the value to be put in (ADR-0044
	// point 2, ADR-0109): a grant or a revocation holds at once.
	Tags []string
}

// Egress is what the agent's launch needs from an opened policy.
type Egress struct {
	// Env is added to the agent's environment: the proxy address, the trust
	// files, and each placeholder.
	Env []string
	// Socket is the Unix socket the agent's only route out connects to.
	Socket string
	// SSHDir, set where the policy carries ssh, is the directory to put at
	// the agent's ~/.ssh, read-only: its configuration, its host keys and
	// its key's agent socket.
	SSHDir string
}

// Connectivity mediates an agent's outbound calls (the Connectivity plane of
// ADR-0039): it opens a policy for the agent before it starts and closes it
// when the agent's session ends.
type Connectivity interface {
	Open(ctx context.Context, agent string, p EgressPolicy) (Egress, error)
	Close(agent string) error
}
