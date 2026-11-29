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

// node is who and where pao runs, as a grant is checked against it.
type node struct {
	// user is the login name pao runs as; empty when it cannot be told.
	user string
	// names are the names the node itself goes by.
	names []string
}

func thisNode() node {
	n := node{names: []string{action.LocalHost}}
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

// local reports whether host names the node itself: one of its names or
// addresses, a loopback address, or the unspecified one (0.0.0.0 reaches this
// node). A grant's host is a name or a dotted IPv4 address (action.Grant
// refuses any other numeric form), so these are the forms to catch.
func (n node) local(host string) bool {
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
func validateGrants(grants map[string]action.Grant, self node) error {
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
