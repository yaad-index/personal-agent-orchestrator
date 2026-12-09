package gate

import (
	"context"
	"encoding/json"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

// The backend's web tools.
const (
	WebSearchTool = "WebSearch"
	WebFetchTool  = "WebFetch"
)

// resolveTimeout bounds the look-up of a fetched URL's host.
const resolveTimeout = 3 * time.Second

// notTheWeb are the addresses that are not the web: this host, its network,
// and those no fetch of the web would name. IsPrivate, IsLoopback and the
// others the netip package names cover the rest.
var notTheWeb = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),     // this network; 0.x reaches this host
	netip.MustParsePrefix("100.64.0.0/10"), // carrier-grade NAT, and overlay networks
	netip.MustParsePrefix("192.0.0.0/24"),  // protocol assignments
	netip.MustParsePrefix("198.18.0.0/15"), // benchmarking
	netip.MustParsePrefix("240.0.0.0/4"),   // reserved, and broadcast
}

// onThisNetwork says why a fetch is not a read of the web, or "" when it is
// one, or when tool is not a fetch: its URL is not http or https, its host is
// this host or an address of a private, link-local or reserved network, or
// names one, or cannot be looked up (ADR-0090 point 4). A fetch is asked
// unless every address its host has is on the web.
func (g *Gate) onThisNetwork(ctx context.Context, tool, canon string) string {
	if tool != WebFetchTool {
		return ""
	}
	var in struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal([]byte(canon), &in); err != nil {
		return "the fetch names no URL pao could read"
	}
	u, err := url.Parse(in.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return "the fetch is not of an http or https URL pao could read"
	}
	host := strings.TrimSuffix(u.Hostname(), ".")
	addrs, err := g.lookup(ctx, host)
	if err != nil || len(addrs) == 0 {
		return "the fetch's host " + host + " could not be looked up"
	}
	for _, a := range addrs {
		if !onTheWeb(a) {
			return "the fetch's host " + host + " is on this host or its network (" + a.String() + ")"
		}
	}
	return ""
}

// lookup returns host's addresses: itself, when it is one.
func (g *Gate) lookup(ctx context.Context, host string) ([]netip.Addr, error) {
	if a, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{a}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, resolveTimeout)
	defer cancel()
	if g.Resolve != nil {
		return g.Resolve(ctx, host)
	}
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

// onTheWeb reports whether a is an address of the web: none of this host's,
// a private or link-local network's, or a reserved one.
func onTheWeb(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsValid() || a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() ||
		a.IsInterfaceLocalMulticast() || a.IsMulticast() || a.IsUnspecified() {
		return false
	}
	for _, p := range notTheWeb {
		if p.Contains(a) {
			return false
		}
	}
	return true
}
