package config

import (
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"os/user"
	"slices"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
)

// Node is who and where pao runs, as a grant is checked against it.
type Node struct {
	// user is the login name pao runs as; empty when it cannot be told.
	user string
	// names are the names the node itself goes by.
	names []string
}

// ThisNode is the node pao runs on, as it is now.
func ThisNode() Node {
	n := Node{names: []string{action.LocalHost}}
	if u, err := user.Current(); err == nil {
		n.user = u.Username
	}
	if h, err := os.Hostname(); err == nil && h != "" {
		short, _, _ := strings.Cut(h, ".")
		n.names = append(n.names, h, short)
	}
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok {
				n.names = append(n.names, ipn.IP.String())
			}
		}
	}
	return n
}

// User is the login name pao runs as; empty when it cannot be told.
func (n Node) User() string { return n.user }

// LocalIP reports whether ip reaches the node itself: a loopback address, the
// unspecified one, or one of the node's own.
func (n Node) LocalIP(ip net.IP) bool {
	return n.local(ip.String())
}

// local reports whether host names the node itself: one of its names or
// addresses, a loopback address, or the unspecified one (0.0.0.0 reaches this
// node). A host's address is a name or a dotted IPv4 address
// (action.ParseTarget refuses any other numeric form), so these are the forms
// to catch.
func (n Node) local(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(host), ".")
	if ip := net.ParseIP(h); ip != nil && (ip.IsLoopback() || ip.IsUnspecified()) {
		return true
	}
	return slices.ContainsFunc(n.names, func(name string) bool { return strings.ToLower(name) == h }) ||
		h == action.LocalHost || strings.HasSuffix(h, ".localhost")
}

// ErrRemovedCommandGrants is a configuration that still names command_grants,
// which ADR-0074 point 5 removed: refused, so a node never runs without the
// grants it expects.
var ErrRemovedCommandGrants = errors.New("command_grants: this key was removed (ADR-0074): a tag now names the hosts it reaches and the commands it may run there under tags.<tag>.exec {hosts, allow, deny}, and each host's connection (port, shell, key, known_hosts) is under hosts.<user@address>")

// ErrRemovedGovernor is a configuration that still names governor, which
// ADR-0048 removed: refused, so an operator learns that /gpao no longer reaches
// an agent rather than finding it silently unanswered.
var ErrRemovedGovernor = errors.New("governor: this key was removed with the governor (ADR-0048): run the /pao command directly, or set the node up from the UI, and delete the governor block")

// validateHosts checks each host the exec tool reaches, keyed by
// user@address, and the connection to it. A host that is the node itself, as
// pao's own user, is refused: a command run as that user could read the
// node's secrets and state, which the exec tool never reaches (ADR-0064 point
// 1). The names checked are the ones the config writes; the executor checks
// the address again once it resolves it.
func validateHosts(hosts map[string]action.Conn, self Node, o Orchestrator) error {
	var errs []error
	for _, name := range slices.Sorted(maps.Keys(hosts)) {
		c := hosts[name]
		t, err := action.ParseTarget(name)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if t.String() != name {
			errs = append(errs, fmt.Errorf("%s: write it as %s", name, t))
			continue
		}
		if err := c.Validate(t); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
			continue
		}
		// The key is the host's own credential: configured, not injected
		// into an agent's calls, and no server's or channel's (ADR-0053 point
		// 1). Tasks may not name it (BoundToGrant).
		switch sec, ok := o.Secret(c.Key); {
		case !ok:
			errs = append(errs, fmt.Errorf("%s: key: no secret named %q is configured", name, c.Key))
		case sec.Inject != nil:
			errs = append(errs, fmt.Errorf("%s: key: secret %q is injected through the egress proxy; a host's key is its own", name, c.Key))
		case o.BoundToUpstream(c.Key) || o.BoundToProvider(c.Key):
			errs = append(errs, fmt.Errorf("%s: key: secret %q is already another credential", name, c.Key))
		}
		if self.local(t.Host) {
			switch {
			case self.user == "":
				errs = append(errs, fmt.Errorf("%s: a host that is this node needs pao's own user known, to refuse it", name))
			case t.User == self.user:
				errs = append(errs, fmt.Errorf("%s: this node as %s, the user pao runs as, would reach pao's own secrets", name, self.user))
			}
		}
		hosts[name] = c // with its defaults
	}
	return errors.Join(errs...)
}

// checkExecScope checks a tag's exec block: a whole scope, every host it names
// one the hosts map connects to.
func checkExecScope(s action.Scope, hosts map[string]action.Conn) error {
	if err := s.Validate(); err != nil {
		return err
	}
	for _, h := range s.Hosts {
		if _, ok := hosts[h]; !ok {
			return fmt.Errorf("hosts: %s has no entry under the node's hosts, which says how pao connects to it", h)
		}
	}
	return nil
}

// SSHKey is the node's key for its confined agents' own ssh, served to each on
// an agent socket and never given to one, and the host keys it trusts.
type SSHKey struct {
	// Key names the secret holding the private key.
	Key string `yaml:"key"`
	// KnownHosts are host key lines, in known_hosts form, trusted beside
	// those of the hosts map. A host no line names is not reached: the first
	// key a host offers is never trusted.
	KnownHosts string `yaml:"known_hosts"`
}

// validateSSH checks the node's ssh key: a configured secret that is no
// other credential, a host's key for the exec tool included.
func validateSSH(o Orchestrator) error {
	if o.SSH == nil {
		return nil
	}
	switch sec, ok := o.Secret(o.SSH.Key); {
	case o.SSH.Key == "":
		return errors.New("key: no secret is named")
	case !ok:
		return fmt.Errorf("key: no secret named %q is configured", o.SSH.Key)
	case sec.Inject != nil:
		return fmt.Errorf("key: secret %q is injected through the egress proxy", o.SSH.Key)
	case o.BoundToUpstream(o.SSH.Key) || o.BoundToProvider(o.SSH.Key) || o.BoundToGrant(o.SSH.Key):
		return fmt.Errorf("key: secret %q is already another credential", o.SSH.Key)
	}
	return nil
}

// SSHKnownHosts are the host key lines a confined agent's ssh trusts: the
// node's ssh known_hosts and every exec host's.
func (o Orchestrator) SSHKnownHosts() string {
	var lines []string
	if o.SSH != nil && strings.TrimSpace(o.SSH.KnownHosts) != "" {
		lines = append(lines, strings.TrimSpace(o.SSH.KnownHosts))
	}
	for _, name := range slices.Sorted(maps.Keys(o.Hosts)) {
		if kh := strings.TrimSpace(o.Hosts[name].KnownHosts); kh != "" {
			lines = append(lines, kh)
		}
	}
	return strings.Join(lines, "\n")
}

// BoundToSSH reports whether the secret named name is the node's ssh key,
// which no task may name.
func (o Orchestrator) BoundToSSH(name string) bool {
	return name != "" && o.SSH != nil && o.SSH.Key == name
}

// BoundToGrant reports whether the secret named name is a host's key, which
// no task may name and no run is given (ADR-0064 point 4).
func (o Orchestrator) BoundToGrant(name string) bool {
	return name != "" && slices.ContainsFunc(slices.Collect(maps.Values(o.Hosts)), func(c action.Conn) bool { return c.Key == name })
}

// ExecTags are the tags with an exec block, sorted: each carries the exec
// tool, and the hosts its block names.
func (o Orchestrator) ExecTags() []string {
	var out []string
	for _, name := range slices.Sorted(maps.Keys(o.Tags)) {
		if o.Tags[name].Exec != nil {
			out = append(out, name)
		}
	}
	return out
}

// ExecToolTags are the tags that carry the exec tool, sorted: those with an
// exec block, and those whose bundles list it, which confers the tool and no
// host (ADR-0074 point 7).
func (o Orchestrator) ExecToolTags() []string {
	out := append(o.ExecTags(), o.BundlesOf(action.ExecTool)...)
	slices.Sort(out)
	return slices.Compact(out)
}
