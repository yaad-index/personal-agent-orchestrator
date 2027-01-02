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

// EgressPolicy configures credential delivery over default-pass egress (ADR-0125).
type EgressPolicy struct {
	// Pass retains legacy explicit pass hosts for configuration compatibility.
	Pass []string
	// Inject lists the credentials put into the agent's calls on its behalf.
	Inject []InjectRule
	// SSH, when set, carries the agent's ssh (ADR-0104 point 5).
	SSH *SSHReach
	// Open serves an unconfined agent on loopback. Only its HTTPS goes through the proxy.
	Open bool
}

// SSHReach is an agent's own ssh: where it may sign, with which node key,
// bounded at signing independently of transport (ADR-0125, ADR-0163).
type SSHReach struct {
	// Hosts maps each authorized signing destination, address:port, to the
	// name of the node key used there.
	Hosts map[string]string
	// KnownHosts are the host key lines it trusts, in known_hosts form.
	KnownHosts string
	// Self is the pao binary the agent's ssh runs to reach the proxy.
	Self string
}

// InjectRule puts one secret into the agent's calls to the hosts it names.
// The agent is given only a placeholder, in the variable Env; the placeholder
// is replaced by the secret's value in a request header or URL path on its way
// to one of Hosts, and an echo of the value in a response is put back to the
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
