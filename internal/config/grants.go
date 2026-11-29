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
// node). A grant's host is a name or a dotted IPv4 address (action.Grant
// refuses any other numeric form), so these are the forms to catch.
func (n Node) local(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(host), ".")
	if ip := net.ParseIP(h); ip != nil && (ip.IsLoopback() || ip.IsUnspecified()) {
		return true
	}
	return slices.ContainsFunc(n.names, func(name string) bool { return strings.ToLower(name) == h }) ||
		h == action.LocalHost || strings.HasSuffix(h, ".localhost")
}

// validateGrants checks each grant, keyed by the tag that confers it. A grant
// to the node itself as pao's own user is refused: a command run as that user
// could read the node's secrets and state, which a grant never reaches
// (ADR-0064 point 1). The names checked are the ones the config writes; the
// executor checks the host again once its pinned configuration resolves it.
func validateGrants(grants map[string]action.Grant, self Node, o Orchestrator) error {
	var errs []error
	for _, tag := range slices.Sorted(maps.Keys(grants)) {
		g := grants[tag]
		if !namePattern.MatchString(tag) {
			errs = append(errs, fmt.Errorf("tag %q must be lowercase letters, digits, '-' or '_'", tag))
			continue
		}
		if err := g.Validate(); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", tag, err))
			continue
		}
		// The key is the grant's own credential: configured, not injected
		// into an agent's calls, and no server's or channel's (ADR-0053 point
		// 1). Tasks may not name it (BoundToGrant).
		switch sec, ok := o.Secret(g.Key); {
		case !ok:
			errs = append(errs, fmt.Errorf("%s: key: no secret named %q is configured", tag, g.Key))
		case sec.Inject != nil:
			errs = append(errs, fmt.Errorf("%s: key: secret %q is injected through the egress proxy; a grant's key is its own", tag, g.Key))
		case o.BoundToUpstream(g.Key) || o.BoundToProvider(g.Key):
			errs = append(errs, fmt.Errorf("%s: key: secret %q is already another credential", tag, g.Key))
		}
		if self.local(g.Host) {
			switch {
			case self.user == "":
				errs = append(errs, fmt.Errorf("%s: a grant to this node needs pao's own user known, to refuse it", tag))
			case g.User == self.user:
				errs = append(errs, fmt.Errorf("%s: a grant to this node as %s, the user pao runs as, would reach pao's own secrets", tag, self.user))
			}
		}
		grants[tag] = g // with its defaults
	}
	return errors.Join(errs...)
}

// BoundToGrant reports whether the secret named name is a command grant's
// key, which no task may name and no run is given (ADR-0064 point 4).
func (o Orchestrator) BoundToGrant(name string) bool {
	return name != "" && slices.ContainsFunc(slices.Collect(maps.Values(o.CommandGrants)), func(g action.Grant) bool { return g.Key == name })
}
