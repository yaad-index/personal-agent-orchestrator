package egress

import (
	"fmt"
	"os"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

// ResolveSecret reads a secret's value from where the orchestrator config holds
// it: a variable's value as read at start, before it was taken out of the
// environment, or a file's as it is now. Its errors name the secret and where
// it was looked for, never a value.
func ResolveSecret(o config.Orchestrator, fromEnv map[string]string) func(name string) ([]byte, error) {
	read := ReadSecret(o, fromEnv)
	return func(name string) ([]byte, error) {
		// A server's, a channel's or a host's key is never
		// resolved into a run (ADR-0053 point 1, ADR-0057 point 3, ADR-0064
		// point 4).
		if o.BoundToUpstream(name) || o.BoundToProvider(name) || o.BoundToGrant(name) || o.BoundToSSH(name) || o.BoundToAccount(name) {
			return nil, fmt.Errorf("no secret named %q is configured", name)
		}
		return read(name)
	}
}

// ProxySecret resolves a secret the egress proxy puts into a call: any a run
// may be given, and an account's login, which only its own agents' rule names
// and which the proxy alone ever holds (ADR-0111 point 2).
func ProxySecret(o config.Orchestrator, fromEnv map[string]string) func(name string) ([]byte, error) {
	run, read := ResolveSecret(o, fromEnv), ReadSecret(o, fromEnv)
	return func(name string) ([]byte, error) {
		if o.BoundToAccount(name) {
			return read(name)
		}
		return run(name)
	}
}

// ReadSecret reads a configured secret's value, from the daemon's environment
// as it was at start or from its file.
func ReadSecret(o config.Orchestrator, fromEnv map[string]string) func(name string) ([]byte, error) {
	return func(name string) ([]byte, error) {
		s, ok := o.Secret(name)
		switch {
		case !ok:
			return nil, fmt.Errorf("no secret named %q is configured", name)
		case s.Env != "":
			v := fromEnv[name]
			if v == "" {
				return nil, fmt.Errorf("secret %q: variable %s is empty", name, s.Env)
			}
			return []byte(v), nil
		default:
			b, err := os.ReadFile(s.File)
			if err != nil {
				return nil, fmt.Errorf("secret %q: %w", name, err)
			}
			return b, nil
		}
	}
}
