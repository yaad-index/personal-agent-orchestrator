package proxy

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/metrics"
)

var errBlocked = errors.New("egress: destination blocked")

// The reasons a refusal is counted under (ADR-0156).
const (
	refusedHost        = "host"
	refusedPlaceholder = "placeholder"
)

// Every refusal reason is a sample from the start, at zero, so the first
// refusal after pao starts is an increase.
func init() { metrics.EgressRefused.Seed(refusedHost, refusedPlaceholder) }

var (
	shared       = netip.MustParsePrefix("100.64.0.0/10")
	benchmarking = netip.MustParsePrefix("198.18.0.0/15")
	nat64        = netip.MustParsePrefix("64:ff9b::/96")
	sixToFour    = netip.MustParsePrefix("2002::/16")
)

func blocked(lan []netip.Prefix, ip netip.Addr, local []net.Addr) bool {
	if ip.Is4In6() || ip.Zone() != "" || !ip.IsGlobalUnicast() || shared.Contains(ip) || benchmarking.Contains(ip) {
		return true
	}
	for _, prefix := range lan {
		if prefix.Contains(ip) {
			return true
		}
	}
	for _, a := range local {
		if n, ok := a.(*net.IPNet); ok && n.IP.Equal(net.IP(ip.AsSlice())) {
			return true
		}
	}
	// Also check the translated destination (RFC 6052) or tunnel endpoint
	// (RFC 3056). Both recursive calls produce IPv4 and stop here.
	switch {
	case nat64.Contains(ip):
		b := ip.As16()
		return blocked(lan, netip.AddrFrom4([4]byte(b[12:])), local)
	case sixToFour.Contains(ip):
		b := ip.As16()
		return blocked(lan, netip.AddrFrom4([4]byte(b[2:6])), local)
	}
	return false
}

// destinations returns only numeric addresses. The dialer never re-resolves
// a checked name. Refresh the node addresses on each dial that checks them.
func (d *Driver) destinations(ctx context.Context, host string, taggedSSH bool) ([]netip.Addr, error) {
	var err error
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var ips []netip.Addr
	if ip, e := netip.ParseAddr(host); e == nil {
		ips = []netip.Addr{ip}
	} else {
		lookup := d.LookupNetIP
		if lookup == nil {
			lookup = net.DefaultResolver.LookupNetIP
		}
		ips, err = lookup(ctx, "ip", host)
		// The system resolver also represents ordinary A records as 16-byte IPs.
		if d.LookupNetIP == nil {
			for i := range ips {
				ips[i] = ips[i].Unmap()
			}
		}
		if err != nil {
			return nil, err
		}
	}
	// An exact SSH grant opens both the configured LAN and the node's
	// own addresses. The other checks in blocked still apply to every IP.
	var lan []netip.Prefix
	var local []net.Addr
	if !taggedSSH {
		lan = d.LAN
		interfaces := d.InterfaceAddrs
		if interfaces == nil {
			interfaces = net.InterfaceAddrs
		}
		local, err = interfaces()
		if err != nil {
			return nil, err
		}
	}
	var allowed []netip.Addr
	for _, ip := range ips {
		if !blocked(lan, ip, local) {
			allowed = append(allowed, ip)
		}
	}
	if len(allowed) == 0 {
		return nil, errBlocked
	}
	return allowed, nil
}

func (d *Driver) dial(ctx context.Context, r *run, addr string, taggedSSH bool) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	ips, err := d.destinations(ctx, host, taggedSSH)
	if err != nil {
		return nil, err
	}
	dial := d.Dial
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	for _, ip := range ips {
		var c net.Conn
		c, err = dial(ctx, "tcp", net.JoinHostPort(ip.String(), port))
		if err == nil {
			d.log().Info("egress: connected", "agent", r.agent, "run", r.id, "host", host, "port", port, "ip", ip.String())
			return c, nil
		}
	}
	return nil, err
}

func (d *Driver) handle(r *run, c net.Conn) {
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
			return d.dial(ctx, r, addr, false)
		},
		DisableCompression: true,
		DisableKeepAlives:  true,
	}
	forward := &httputil.ReverseProxy{
		Rewrite:   func(p *httputil.ProxyRequest) { p.Out.Host = p.Out.URL.Host },
		Transport: transport,
		ErrorLog:  discardLog,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			if errors.Is(err, errBlocked) {
				metrics.EgressRefused.Inc(refusedHost)
				http.Error(w, "destination blocked", http.StatusForbidden)
				return
			}
			w.WriteHeader(http.StatusBadGateway)
		},
	}
	srv := http.Server{ReadHeaderTimeout: 30 * time.Second, ErrorLog: discardLog}
	srv.Handler = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		metrics.EgressRequests.Inc()
		if req.Method != http.MethodConnect {
			if req.URL.Scheme != "http" || req.URL.Hostname() == "" || req.URL.User != nil {
				http.Error(w, "absolute HTTP URL required", http.StatusForbidden)
				return
			}
			forward.ServeHTTP(w, req)
			return
		}
		host, port, err := net.SplitHostPort(req.Host)
		host = strings.TrimSuffix(strings.ToLower(host), ".")
		if ip := net.ParseIP(host); ip != nil {
			// One address is one destination however it is written, as
			// CheckSSHHost writes a tag's ssh hosts.
			host = ip.String()
		}
		n, e := strconv.ParseUint(port, 10, 16)
		if err != nil || host == "" || e != nil || n == 0 {
			http.Error(w, "invalid destination", http.StatusForbidden)
			return
		}
		port = strconv.Itoa(int(n))
		conn, b, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		tunnel := &bufConn{Conn: conn, r: b.Reader}
		if port == "443" && len(r.inject[host]) > 0 {
			// Reject blocked targets before accepting TLS or resolving secrets.
			// The upstream transport checks again at each actual dial.
			if _, err := d.destinations(req.Context(), host, false); err != nil {
				if errors.Is(err, errBlocked) {
					metrics.EgressRefused.Inc(refusedHost)
					refuse(tunnel, "destination blocked")
				} else {
					badGateway(tunnel)
				}
				return
			}
			d.intercept(r, tunnel, host)
			return
		}
		d.tunnelTo(r, tunnel, net.JoinHostPort(host, port))
	})
	_ = srv.Serve(newOneConn(c))
}
