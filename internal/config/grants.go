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

	"go.yaml.in/yaml/v3"

	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/proxy"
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

// SSHKeys are the node's named keys for its confined agents' own ssh, each
// served on the agent's socket and never given to it, and the host keys they
// trust (ADR-0163). A tag's ssh host names the key used there.
type SSHKeys struct {
	// Keys are the named keys, by name.
	Keys map[string]SSHKey `yaml:"keys"`
	// KnownHosts are host key lines, in known_hosts form, trusted beside
	// those of the hosts map. A host no line names is not reached: the first
	// key a host offers is never trusted.
	KnownHosts string `yaml:"known_hosts"`
	// LegacyKey is the one node key ADR-0163 removed; a config naming it is
	// refused with ErrLegacySSHKey, whatever its value, an empty or null one
	// included. It is a node so that its presence is seen: a null value
	// decodes to no string at all. A zero node is never written back out.
	LegacyKey yaml.Node `yaml:"key,omitempty" json:"-"`
}

// SSHKey is one named key: the secret holding its private key.
type SSHKey struct {
	Secret string `yaml:"secret"`
}

// ErrLegacySSHKey refuses the one node key ADR-0163 removed.
var ErrLegacySSHKey = errors.New("key: the single node key was removed (ADR-0163), with no default key: define each key as ssh.keys.<name>: {secret: <secret>}, and give every tag ssh host its key, as {host: <address>, key: <name>}")

// SSHHost is a host a tag's ssh reaches, address[:port], and the name of the
// node key used there (ADR-0163 point 2).
type SSHHost struct {
	Host string `yaml:"host" json:"host"`
	Key  string `yaml:"key" json:"key"`
}

// UnmarshalYAML reads an ssh host. A bare address, the form before ADR-0163,
// is read as a host that names no key, which validation refuses with the
// form to write instead.
func (h *SSHHost) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		*h = SSHHost{Host: n.Value}
		return nil
	}
	if n.Kind == yaml.MappingNode {
		// Decode here starts a decoder of its own, without the config's
		// strict field check, so the fields are checked first.
		for i := 0; i+1 < len(n.Content); i += 2 {
			if k := n.Content[i]; k.Value != "host" && k.Value != "key" {
				return fmt.Errorf("line %d: field %s not found in an ssh host, which has host and key", k.Line, k.Value)
			}
		}
	}
	type plain SSHHost
	var p plain
	if err := n.Decode(&p); err != nil {
		return err
	}
	*h = SSHHost(p)
	return nil
}

// validateSSH checks the node's ssh keys: each a configured secret that is
// no other credential, a host's key for the exec tool included.
func validateSSH(o Orchestrator) error {
	if o.SSH == nil {
		return nil
	}
	if !o.SSH.LegacyKey.IsZero() {
		return ErrLegacySSHKey
	}
	var errs []error
	for _, name := range slices.Sorted(maps.Keys(o.SSH.Keys)) {
		secret := o.SSH.Keys[name].Secret
		switch sec, ok := o.Secret(secret); {
		case !namePattern.MatchString(name):
			errs = append(errs, fmt.Errorf("keys.%s: a key name must start with a lowercase letter or digit, then lowercase letters, digits, '-' or '_'", name))
		case secret == "":
			errs = append(errs, fmt.Errorf("keys.%s: no secret is named", name))
		case !ok:
			errs = append(errs, fmt.Errorf("keys.%s: no secret named %q is configured", name, secret))
		case sec.Inject != nil:
			errs = append(errs, fmt.Errorf("keys.%s: secret %q is injected through the egress proxy", name, secret))
		case o.BoundToUpstream(secret) || o.BoundToProvider(secret) || o.BoundToGrant(secret) || o.BoundToAccount(secret) || o.BoundToSpeech(secret):
			errs = append(errs, fmt.Errorf("keys.%s: secret %q is already another credential", name, secret))
		}
	}
	return errors.Join(errs...)
}

// checkSSHHosts checks every tag's ssh hosts (ADR-0163 points 2 and 3): each
// an address the proxy can match, naming a key the node defines, and one
// key for each address:port across the node.
func checkSSHHosts(o Orchestrator) error {
	keyOf, by := map[string]string{}, map[string]string{}
	for _, tag := range slices.Sorted(maps.Keys(o.Tags)) {
		for i, h := range o.Tags[tag].SSH {
			at := fmt.Sprintf("tags.%s.ssh[%d]", tag, i)
			hp, err := proxy.CheckSSHHost(h.Host)
			if err != nil {
				return fmt.Errorf("%s: %w", at, err)
			}
			if h.Key == "" {
				return fmt.Errorf("%s: ssh host %q names no key: every tag ssh host names the node key used there, as {host: %s, key: <name>} with the key under ssh.keys (ADR-0163)", at, h.Host, h.Host)
			}
			if _, ok := o.SSHKeySecret(h.Key); !ok {
				return fmt.Errorf("%s: ssh host %q names key %q, which the node does not define under ssh.keys", at, h.Host, h.Key)
			}
			if k, ok := keyOf[hp]; ok && k != h.Key {
				return fmt.Errorf("%s: ssh host %s names key %q, but %s names key %q for it: one host has one key across the node", at, hp, h.Key, by[hp], k)
			}
			keyOf[hp], by[hp] = h.Key, fmt.Sprintf("tags.%s", tag)
		}
	}
	return nil
}

// SSHKeySecret is the secret holding the named ssh key, and whether the node
// defines that key.
func (o Orchestrator) SSHKeySecret(name string) (string, bool) {
	if o.SSH == nil || name == "" {
		return "", false
	}
	k, ok := o.SSH.Keys[name]
	return k.Secret, ok && k.Secret != ""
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

// BoundToSSH reports whether the secret named name holds one of the node's
// ssh keys, which no task may name.
func (o Orchestrator) BoundToSSH(name string) bool {
	if name == "" || o.SSH == nil {
		return false
	}
	return slices.ContainsFunc(slices.Collect(maps.Values(o.SSH.Keys)), func(k SSHKey) bool { return k.Secret == name })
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
