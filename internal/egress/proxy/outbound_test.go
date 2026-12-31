package proxy

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/metrics"
	"github.com/yaad-index/personal-agent-orchestrator/internal/testdir"
)

func TestBlockedDestinations(t *testing.T) {
	lan := []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("2001:db8:1::/48")}
	local := []net.Addr{&net.IPNet{IP: net.ParseIP("203.0.113.7")}}
	for _, ip := range []string{
		"198.18.0.0", "198.19.255.255",
		"64:ff9b::169.254.169.254", "64:ff9b::192.0.2.5", "64:ff9b::203.0.113.7",
		"2002:7f00:1::1", "2002:c000:205::1", "2002:cb00:7107::1",
		"127.0.0.1", "127.99.1.1", "::1", "0.0.0.0", "::",
		"169.254.169.254",
		"100.64.0.1", "100.127.255.255", "fe80::1",
		"::ffff:127.0.0.1", "::ffff:192.168.0.1", "192.0.2.5", "2001:db8:1::2", "203.0.113.7",
	} {
		assert.True(t, blocked(lan, netip.MustParseAddr(ip), local), ip)
	}
	for _, ip := range []string{"203.0.113.8", "2001:db8:2::1", "100.128.0.1", "198.20.0.1", "64:ff9b::203.0.113.8", "2002:cb00:7108::1"} {
		assert.False(t, blocked(lan, netip.MustParseAddr(ip), local), ip)
	}
}

func TestHomeNetworkDestinations(t *testing.T) {
	local := []net.Addr{
		&net.IPNet{IP: net.ParseIP("10.0.0.2")},
		&net.IPNet{IP: net.ParseIP("fd00::2")},
	}
	var lan []netip.Prefix
	for _, ip := range []string{"10.0.0.1", "172.31.0.1", "192.168.1.1", "fc00::1", "fd00::1"} {
		assert.False(t, blocked(lan, netip.MustParseAddr(ip), local), ip)
	}
	for _, ip := range []string{"10.0.0.2", "fd00::2", "64:ff9b::10.0.0.2", "2002:a00:2::1"} {
		assert.True(t, blocked(lan, netip.MustParseAddr(ip), local), ip)
	}
	lan = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/24"), netip.MustParsePrefix("fd00::/64")}
	for _, ip := range []string{"10.0.0.1", "fd00::1", "64:ff9b::10.0.0.1", "2002:a00:1::1"} {
		assert.True(t, blocked(lan, netip.MustParseAddr(ip), local), ip)
	}
	assert.False(t, blocked(lan, netip.MustParseAddr("10.0.1.1"), local))
}

func TestProxyChecksEachDestinationBeforeDial(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		assert.Empty(t, req.Header.Get("Proxy-Authorization"))
		if req.URL.Path == "/redirect" {
			http.Redirect(w, req, "http://internal.test/secret", http.StatusFound)
			return
		}
		_, _ = io.WriteString(w, req.Host)
	}))
	defer upstream.Close()
	var calls, lookups atomic.Int32
	var log bytes.Buffer
	d := Driver{Dir: testdir.Short(t), SystemBundle: os.DevNull, Log: slog.New(slog.NewTextHandler(&log, nil)),
		Secrets: core.SecretResolverFunc(func(string) ([]byte, error) { t.Error("resolved a blocked secret"); return nil, nil }),
		LookupNetIP: func(_ context.Context, _, host string) ([]netip.Addr, error) {
			ip := "192.168.42.5"
			if host == "internal.test" || (host == "moving.test" && lookups.Add(1) > 1) {
				ip = "169.254.169.254"
			}
			return []netip.Addr{netip.MustParseAddr(ip)}, nil
		},
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			calls.Add(1)
			assert.Equal(t, "192.168.42.5:80", addr)
			return (&net.Dialer{}).DialContext(ctx, network, upstream.Listener.Addr().String())
		}}
	eg, err := d.Open(t.Context(), "worker", core.EgressPolicy{Inject: []core.InjectRule{{Secret: "token", Hosts: []string{"internal.test"}, Env: "TOKEN"}}})
	require.NoError(t, err)
	defer func() { _ = d.Close("worker") }()
	dial := func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", eg.Socket)
	}
	tr := &http.Transport{Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: "proxy"}), DialContext: dial}
	defer tr.CloseIdleConnections()
	c := http.Client{Transport: tr, Timeout: 5 * time.Second}
	get := func(addr string, status int) string {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, addr, nil)
		require.NoError(t, err)
		req.Header.Set("Proxy-Authorization", "private")
		resp, err := c.Do(req)
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Equal(t, status, resp.StatusCode)
		return string(body)
	}
	requests, refused := metrics.EgressRequests.Value(), metrics.EgressRefused.Value(refusedHost)
	assert.Equal(t, "moving.test", get("http://moving.test/package?secret=hidden", 200))
	get("http://moving.test/package", 403)
	get("http://lan.test/redirect", 403)
	get("http://127.0.0.1/", 403)
	for _, addr := range []string{"internal.test:443", "internal.test:2222", "[::ffff:127.0.0.1]:443"} {
		conn, err := dial(t.Context(), "", "")
		require.NoError(t, err)
		_, err = fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", addr, addr)
		require.NoError(t, err)
		resp, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: http.MethodConnect})
		require.NoError(t, err)
		assert.Equal(t, http.StatusForbidden, resp.StatusCode)
		_ = conn.Close()
	}
	require.NoError(t, d.Close("worker"))
	assert.EqualValues(t, 2, calls.Load())
	assert.Equal(t, 8.0, metrics.EgressRequests.Value()-requests, "five plain requests, the redirect followed included, and three CONNECTs")
	assert.Equal(t, 6.0, metrics.EgressRefused.Value(refusedHost)-refused, "every blocked destination, plain or CONNECT")
	assert.Contains(t, log.String(), "agent=worker run=")
	assert.Contains(t, log.String(), "host=moving.test port=80")
	assert.NotContains(t, log.String(), "hidden")
	assert.NotContains(t, log.String(), "private")
}
