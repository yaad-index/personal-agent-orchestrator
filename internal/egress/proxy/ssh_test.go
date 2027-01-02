package proxy_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/egresstest"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/proxy"
	"github.com/yaad-index/personal-agent-orchestrator/internal/testdir"
)

// sshFixture is a driver whose every dial reaches one echo server,
// with two node keys, "node-key" and "other-key".
type sshFixture struct {
	d     *proxy.Driver
	pub   ssh.PublicKey
	other ssh.PublicKey
}

// newKey makes an ed25519 key: its PEM and its public half.
func newKey(t *testing.T) ([]byte, ssh.PublicKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	block, err := ssh.MarshalPrivateKey(priv, "")
	require.NoError(t, err)
	sshPub, err := ssh.NewPublicKey(pub)
	require.NoError(t, err)
	return pem.EncodeToMemory(block), sshPub
}

func newSSHFixture(t *testing.T) *sshFixture {
	t.Helper()
	keyPEM, sshPub := newKey(t)
	otherPEM, otherPub := newKey(t)

	echo, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = echo.Close() })
	go func() {
		for {
			c, err := echo.Accept()
			if err != nil {
				return
			}
			go func() { _, _ = io.Copy(c, c); _ = c.Close() }()
		}
	}()
	dir := testdir.Short(t)
	f := &sshFixture{pub: sshPub, other: otherPub}
	f.d = &proxy.Driver{
		Dir: dir,
		SSHKey: core.SecretResolverFunc(func(name string) ([]byte, error) {
			switch name {
			case "node-key":
				return append([]byte(nil), keyPEM...), nil
			case "other-key":
				return append([]byte(nil), otherPEM...), nil
			}
			return nil, fmt.Errorf("no secret %q", name)
		}),
		LookupNetIP: egresstest.LookupPublic,
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			var nd net.Dialer
			return nd.DialContext(ctx, network, echo.Addr().String())
		},
	}
	return f
}

// keyed gives each host the key "node-key".
func keyed(hosts ...string) map[string]string {
	m := map[string]string{}
	for _, h := range hosts {
		m[h] = "node-key"
	}
	return m
}

func (f *sshFixture) open(t *testing.T, agentName string, hosts ...string) core.Egress {
	t.Helper()
	eg, err := f.d.Open(context.Background(), agentName, core.EgressPolicy{SSH: &core.SSHReach{
		Hosts: keyed(hosts...), KnownHosts: "web1.example " + string(ssh.MarshalAuthorizedKey(f.pub)), Self: "/opt/pao/bin/pao"}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = f.d.Close(agentName) })
	return eg
}

// connect asks the proxy at sock for a tunnel to addr and reports its status;
// a tunnel opened is checked to carry bytes both ways.
func connect(t *testing.T, sock, addr string) int {
	t.Helper()
	c, err := net.Dial("unix", sock)
	require.NoError(t, err)
	defer func() { _ = c.Close() }()
	_, err = fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", addr, addr)
	require.NoError(t, err)
	br := bufio.NewReader(c)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	require.NoError(t, err)
	if resp.StatusCode == http.StatusOK {
		_, err = io.WriteString(c, "SSH-2.0-x\r\n")
		require.NoError(t, err)
		line, err := br.ReadString('\n')
		require.NoError(t, err)
		assert.Equal(t, "SSH-2.0-x\r\n", line, "carried both ways")
	}
	return resp.StatusCode
}

func TestSSHTagOpensOnlyExactLANDestination(t *testing.T) {
	f := newSSHFixture(t)
	f.d.LAN = []netip.Prefix{netip.MustParsePrefix("0.0.0.0/0")}
	// This destination is both on the node and inside the configured block.
	f.d.InterfaceAddrs = func() ([]net.Addr, error) {
		return []net.Addr{&net.IPNet{IP: net.ParseIP("10.0.0.5")}}, nil
	}
	f.d.LookupNetIP = func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("10.0.0.5")}, nil
	}
	eg := f.open(t, "a", "web1.example:22", "files.example:2222", "127.0.0.1:22")
	for _, addr := range []string{"web1.example:22", "files.example:2222"} {
		assert.Equal(t, http.StatusOK, connect(t, eg.Socket, addr), addr)
	}
	for _, addr := range []string{"web1.example:2222", "files.example:22", "other.example:22", "10.0.0.5:22", "127.0.0.1:22"} {
		assert.Equal(t, http.StatusForbidden, connect(t, eg.Socket, addr), addr)
	}
	other := f.open(t, "b")
	assert.Equal(t, http.StatusForbidden, connect(t, other.Socket, "web1.example:22"))
}

func TestTransportDoesNotRequireAnSSHTag(t *testing.T) {
	f := newSSHFixture(t)
	eg := f.open(t, "a", "web1.example:22")
	for _, a := range []string{"web1.example:22", "other.example:22", "web1.example:2222"} {
		assert.Equal(t, http.StatusOK, connect(t, eg.Socket, a))
	}
	assert.Equal(t, http.StatusOK, connect(t, eg.Socket, "10.0.0.5:2222"))
	assert.Equal(t, http.StatusForbidden, connect(t, eg.Socket, "127.0.0.1:2222"))
}

func TestTheAgentsSSHDirectoryHoldsItsConfigurationHostKeysAndASigningAgent(t *testing.T) {
	f := newSSHFixture(t)
	eg := f.open(t, "a", "web1.example:22")
	require.NotEmpty(t, eg.SSHDir)

	conf, err := os.ReadFile(filepath.Join(eg.SSHDir, "config"))
	require.NoError(t, err)
	for _, want := range []string{"ProxyCommand '/opt/pao/bin/pao' egress-connect %h %p", "IdentityAgent ~/.ssh/agent.sock", "StrictHostKeyChecking yes", "UserKnownHostsFile ~/.ssh/known_hosts", "ForwardAgent no"} {
		assert.Contains(t, string(conf), want)
	}
	kh, err := os.ReadFile(filepath.Join(eg.SSHDir, "known_hosts"))
	require.NoError(t, err)
	assert.Equal(t, "web1.example "+string(ssh.MarshalAuthorizedKey(f.pub)), string(kh))
	entries, err := os.ReadDir(eg.SSHDir)
	require.NoError(t, err)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	assert.ElementsMatch(t, []string{"config", "known_hosts", "agent.sock"}, names, "the key itself is never written")

	c, err := net.Dial("unix", filepath.Join(eg.SSHDir, "agent.sock"))
	require.NoError(t, err)
	defer func() { _ = c.Close() }()
	ag := agent.NewClient(c)
	keys, err := ag.List()
	require.NoError(t, err)
	assert.Empty(t, keys, "no key is listed before a session-bind names the destination")
	_, err = ag.Sign(f.pub, []byte("data"))
	require.Error(t, err, "no unbound signing")
	_, other, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	assert.Error(t, ag.Add(agent.AddedKey{PrivateKey: other}), "nothing added")
	assert.Error(t, ag.RemoveAll(), "nothing taken")
	assert.Error(t, ag.Lock([]byte("x")))
	keys, err = ag.List()
	require.NoError(t, err)
	assert.Empty(t, keys)

	require.NoError(t, f.d.Close("a"))
	assert.NoDirExists(t, eg.SSHDir)
}

func TestAnSSHPolicyIsChecked(t *testing.T) {
	f := newSSHFixture(t)
	for name, s := range map[string]core.SSHReach{
		"host with no port": {Hosts: keyed("web1.example"), Self: "/p"},
		"upper case":        {Hosts: keyed("Web1.example:22"), Self: "/p"},
		"no key":            {Hosts: map[string]string{"web1.example:22": ""}, Self: "/p"},
		"bad key name":      {Hosts: map[string]string{"web1.example:22": "Node Key"}, Self: "/p"},
		"relative self":     {Self: "pao"},
	} {
		_, err := f.d.Open(context.Background(), "a", core.EgressPolicy{SSH: &s})
		assert.Error(t, err, name)
		_ = f.d.Close("a")
	}
}

func TestCheckSSHHost(t *testing.T) {
	for in, want := range map[string]string{
		"web1.example":        "web1.example:22",
		"web1.example:2222":   "web1.example:2222",
		"192.168.1.9":         "192.168.1.9:22",
		"192.168.1.9:22":      "192.168.1.9:22",
		"[fd00::9]:22":        "[fd00::9]:22",
		"fd00::9":             "[fd00::9]:22",
		"2001:0db8::1":        "[2001:db8::1]:22",
		"[2001:0db8:0::1]:22": "[2001:db8::1]:22",
	} {
		got, err := proxy.CheckSSHHost(in)
		require.NoError(t, err, in)
		assert.Equal(t, want, got, in)
	}
	for _, in := range []string{"", "web1", "Web1.example", "web1.example:0", "web1.example:70000", "web1.example:x", "web1.example:022", "*.example", "user@web1.example"} {
		_, err := proxy.CheckSSHHost(in)
		assert.Error(t, err, in)
	}
}

func TestADriverThatResolvesNoSSHKeyGivesNoSSH(t *testing.T) {
	f := newSSHFixture(t)
	f.d.Secrets, f.d.SSHKey = f.d.SSHKey, nil
	_, err := f.d.Open(context.Background(), "a", core.EgressPolicy{SSH: &core.SSHReach{Self: "/opt/pao/bin/pao"}})
	t.Cleanup(func() { _ = f.d.Close("a") })
	require.ErrorContains(t, err, "resolves no ssh key", "Secrets is never asked for the key")
}

// sshServer is an in-process ssh server every dial of the fixture's driver
// reaches. All its destinations serve the SAME host key and accept both node
// keys: only the proxy's observation of the exchange tells them apart, and
// only the agent socket decides which key is offered.
type sshServer struct {
	binary        string
	host          ssh.Signer
	authenticated chan bool
	mu            sync.Mutex
	offered       [][]byte
}

func newSSHServer(t *testing.T, f *sshFixture) *sshServer {
	t.Helper()
	binary, err := exec.LookPath("ssh")
	if err != nil {
		t.Skip("ssh not installed")
	}
	_, private, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	host, err := ssh.NewSignerFromKey(private)
	require.NoError(t, err)
	srv := &sshServer{binary: binary, host: host, authenticated: make(chan bool, 1)}
	server := &ssh.ServerConfig{PublicKeyCallback: func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
		srv.mu.Lock()
		srv.offered = append(srv.offered, k.Marshal())
		srv.mu.Unlock()
		if !bytes.Equal(k.Marshal(), f.pub.Marshal()) && !bytes.Equal(k.Marshal(), f.other.Marshal()) {
			return nil, fmt.Errorf("unexpected key")
		}
		return nil, nil
	}}
	server.AddHostKey(host)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	f.d.Dial = func(ctx context.Context, _, _ string) (net.Conn, error) {
		go func() {
			peer, err := listener.Accept()
			if err != nil {
				return
			}
			defer func() { _ = peer.Close() }()
			_ = peer.SetDeadline(time.Now().Add(8 * time.Second))
			// The server sees authentication complete before the session closes.
			_, _, _, err = ssh.NewServerConn(peer, server)
			srv.authenticated <- err == nil
		}()
		return (&net.Dialer{}).DialContext(ctx, "tcp", listener.Addr().String())
	}
	return srv
}

// known trusts the server's host key under each of addrs, address:port.
func (srv *sshServer) known(addrs ...string) string {
	var names []string
	for _, a := range addrs {
		h, p, _ := net.SplitHostPort(a)
		names = append(names, "["+h+"]:"+p)
	}
	return strings.Join(names, ",") + " " + string(ssh.MarshalAuthorizedKey(srv.host.PublicKey()))
}

// login runs the real ssh client through a tunnel the agent's proxy opens to
// addr, with the agent's socket as its only identity. between runs once the
// tunnel is open, before ssh starts. It reports whether the server saw a
// login and the public keys the client offered it.
func (srv *sshServer) login(t *testing.T, eg core.Egress, addr string, between func()) (bool, [][]byte) {
	t.Helper()
	srv.mu.Lock()
	srv.offered = nil
	srv.mu.Unlock()
	tunnel, err := net.Dial("unix", eg.Socket)
	require.NoError(t, err)
	defer func() { _ = tunnel.Close() }()
	_, err = fmt.Fprintf(tunnel, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", addr, addr)
	require.NoError(t, err)
	br := bufio.NewReader(tunnel)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)
	if between != nil {
		between()
	}
	// Bridge the already established tunnel to the test client.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = ln.Close() }()
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = c.Close() }()
		go func() { _, _ = io.Copy(tunnel, c); _ = tunnel.Close() }()
		_, _ = io.Copy(c, br)
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, srv.binary, "-F", "/dev/null", "-o", "IdentityFile=none", "-o", "IdentityAgent="+filepath.Join(eg.SSHDir, "agent.sock"), "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null", "-p", fmt.Sprint(ln.Addr().(*net.TCPAddr).Port), "127.0.0.1", "true")
	out, _ := cmd.CombinedOutput()
	select {
	case ok := <-srv.authenticated:
		srv.mu.Lock()
		defer srv.mu.Unlock()
		var offered [][]byte // each key once, in the order offered
		for _, k := range srv.offered {
			if !slices.ContainsFunc(offered, func(o []byte) bool { return bytes.Equal(o, k) }) {
				offered = append(offered, k)
			}
		}
		t.Logf("ssh %s: %s", addr, out)
		return ok, offered
	case <-ctx.Done():
		t.Fatalf("ssh timed out: %s", out)
	}
	return false, nil
}

// TestSSHSigningRequiresTheConfiguredHostAndPort pins ADR-0125: a key signs
// only for a live session to the tag-named host on its configured port, and
// not once the tag is gone. A destination that may not sign is offered no key
// at all (ADR-0163 point 4).
func TestSSHSigningRequiresTheConfiguredHostAndPort(t *testing.T) {
	f := newSSHFixture(t)
	srv := newSSHServer(t, f)
	var revoked atomic.Bool
	f.d.SSHHosts = func(string) map[string]string {
		if revoked.Load() {
			return nil
		}
		return keyed("web1.example:2222")
	}
	known := srv.known("web1.example:2222", "web1.example:2223", "other.example:2222")
	eg, err := f.d.Open(t.Context(), "a", core.EgressPolicy{SSH: &core.SSHReach{Hosts: keyed("web1.example:2222"), KnownHosts: known, Self: "/opt/pao/bin/pao"}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = f.d.Close("a") })
	for _, tc := range []struct {
		addr   string
		revoke bool
		want   bool
	}{{"web1.example:2222", false, true}, {"web1.example:2223", false, false}, {"other.example:2222", false, false}, {"web1.example:2222", true, false}} {
		t.Run(tc.addr, func(t *testing.T) {
			ok, offered := srv.login(t, eg, tc.addr, func() { revoked.Store(tc.revoke) })
			require.Equal(t, tc.want, ok)
			if tc.want {
				assert.Equal(t, [][]byte{f.pub.Marshal()}, offered)
			} else {
				assert.Empty(t, offered, "no key offered")
			}
		})
	}
}

// TestEachHostIsOfferedOnlyTheKeyItsTagNames pins ADR-0163 point 4: an agent
// whose tags name two hosts with two keys signs into each with its own key
// alone, a host never sees the other key, and a tag's key change holds at
// once.
func TestEachHostIsOfferedOnlyTheKeyItsTagNames(t *testing.T) {
	f := newSSHFixture(t)
	srv := newSSHServer(t, f)
	var hosts atomic.Pointer[map[string]string]
	hosts.Store(&map[string]string{"web1.example:2222": "node-key", "files.example:2222": "other-key"})
	f.d.SSHHosts = func(string) map[string]string { return *hosts.Load() }
	eg, err := f.d.Open(t.Context(), "a", core.EgressPolicy{SSH: &core.SSHReach{Hosts: *hosts.Load(), KnownHosts: srv.known("web1.example:2222", "files.example:2222"), Self: "/opt/pao/bin/pao"}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = f.d.Close("a") })

	ok, offered := srv.login(t, eg, "web1.example:2222", nil)
	require.True(t, ok)
	assert.Equal(t, [][]byte{f.pub.Marshal()}, offered, "web1 sees node-key alone")
	ok, offered = srv.login(t, eg, "files.example:2222", nil)
	require.True(t, ok)
	assert.Equal(t, [][]byte{f.other.Marshal()}, offered, "files sees other-key alone")

	hosts.Store(&map[string]string{"web1.example:2222": "node-key", "files.example:2222": "node-key"})
	ok, offered = srv.login(t, eg, "files.example:2222", nil)
	require.True(t, ok)
	assert.Equal(t, [][]byte{f.pub.Marshal()}, offered, "the tag's new key, at once")

	hosts.Store(&map[string]string{"web1.example:2222": "missing-key"})
	ok, offered = srv.login(t, eg, "web1.example:2222", nil)
	assert.False(t, ok, "a key that does not resolve signs nothing")
	assert.Empty(t, offered)
}

// TestATagsSSHDestinationIsReachedWithoutTheRunsOwnSSH pins issue #919: the
// LAN block is crossed by the ssh destinations of the tags the agent carries
// now, read at each CONNECT, whether or not the run was given ssh of its own.
// A task's one-off is opened with no ssh, so nothing is signed for it, on a
// node that defines the key its tags name, and still reaches its tags'
// destinations.
func TestATagsSSHDestinationIsReachedWithoutTheRunsOwnSSH(t *testing.T) {
	f := newSSHFixture(t)
	var resolved atomic.Int32
	key := f.d.SSHKey
	f.d.SSHKey = core.SecretResolverFunc(func(name string) ([]byte, error) {
		resolved.Add(1)
		return key.Resolve(name)
	})
	f.d.LAN = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	f.d.LookupNetIP = func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("10.0.0.5")}, nil
	}
	var tagged atomic.Pointer[map[string]string]
	tagged.Store(&map[string]string{})
	f.d.SSHHosts = func(agent string) map[string]string {
		if agent != "one-off" {
			return nil
		}
		return *tagged.Load()
	}
	eg, err := f.d.Open(context.Background(), "one-off", core.EgressPolicy{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = f.d.Close("one-off") })
	other, err := f.d.Open(context.Background(), "other", core.EgressPolicy{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = f.d.Close("other") })

	assert.Equal(t, http.StatusForbidden, connect(t, eg.Socket, "lan-host.example:22"), "no tag names it yet")
	// The tag is gained while the agent runs: nothing else is done.
	tagged.Store(&map[string]string{"10.0.0.5:22": "node-key", "lan-host.example:22": "node-key", "[2001:db8::1]:22": "node-key"})
	for _, addr := range []string{"lan-host.example:22", "10.0.0.5:22", "[2001:0db8:0::1]:22"} {
		assert.Equal(t, http.StatusOK, connect(t, eg.Socket, addr), addr)
	}
	assert.Zero(t, resolved.Load(), "no key is resolved for a run opened with no ssh")
	for _, addr := range []string{"lan-host.example:2222", "10.0.0.6:22", "other.example:22"} {
		assert.Equal(t, http.StatusForbidden, connect(t, eg.Socket, addr), addr)
	}
	assert.Equal(t, http.StatusForbidden, connect(t, other.Socket, "lan-host.example:22"), "an agent not carrying the tag")
	// And lost again.
	tagged.Store(&map[string]string{})
	assert.Equal(t, http.StatusForbidden, connect(t, eg.Socket, "lan-host.example:22"), "the tag is gone")
}

// TestATagsSSHDestinationFollowsTheTagsNotTheLaunch pins that an agent opened
// with ssh reaches the destinations its tags name now, not those it was
// opened with.
func TestATagsSSHDestinationFollowsTheTagsNotTheLaunch(t *testing.T) {
	f := newSSHFixture(t)
	f.d.LAN = []netip.Prefix{netip.MustParsePrefix("0.0.0.0/0")}
	f.d.LookupNetIP = func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("10.0.0.5")}, nil
	}
	f.d.SSHHosts = func(string) map[string]string { return keyed("added.example:22") }
	eg := f.open(t, "a", "launched.example:22")
	assert.Equal(t, http.StatusOK, connect(t, eg.Socket, "added.example:22"))
	assert.Equal(t, http.StatusForbidden, connect(t, eg.Socket, "launched.example:22"))
}

// No configured LAN block: only the node's interface address blocks the dial.
func TestSSHTagOpensOnlyExactNodeDestination(t *testing.T) {
	f := newSSHFixture(t)
	f.d.SSHKey = nil
	ip := netip.MustParseAddr("10.0.0.5")
	f.d.InterfaceAddrs = func() ([]net.Addr, error) {
		return []net.Addr{&net.IPNet{IP: net.IP(ip.AsSlice())}}, nil
	}
	f.d.LookupNetIP = func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{ip}, nil
	}
	var granted atomic.Bool
	f.d.SSHHosts = func(agent string) map[string]string {
		if agent == "worker" && granted.Load() {
			return keyed("node.example:22")
		}
		return nil
	}
	eg, err := f.d.Open(t.Context(), "worker", core.EgressPolicy{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = f.d.Close("worker") })

	const dest = "node.example:22"
	assert.Equal(t, http.StatusForbidden, connect(t, eg.Socket, dest))
	granted.Store(true)
	assert.Equal(t, http.StatusOK, connect(t, eg.Socket, dest))
	for _, addr := range []string{"node.example:2222", "alias.example:22", "10.0.0.5:22"} {
		assert.Equal(t, http.StatusForbidden, connect(t, eg.Socket, addr), addr)
	}
	granted.Store(false)
	assert.Equal(t, http.StatusForbidden, connect(t, eg.Socket, dest))
}
