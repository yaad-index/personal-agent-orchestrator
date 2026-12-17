package egress_test

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress"
)

// sshFixture is a driver whose every dial reaches one echo server, the
// addresses dialled recorded, with a node key named "node-key".
type sshFixture struct {
	d      *egress.Driver
	pub    ssh.PublicKey
	mu     sync.Mutex
	dialed []string
	asked  []string
	allow  bool
	now    time.Time
}

func newSSHFixture(t *testing.T) *sshFixture {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	block, err := ssh.MarshalPrivateKey(priv, "")
	require.NoError(t, err)
	keyPEM := pem.EncodeToMemory(block)
	sshPub, err := ssh.NewPublicKey(pub)
	require.NoError(t, err)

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
	dir, err := os.MkdirTemp("", "eg")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	f := &sshFixture{pub: sshPub, now: time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)}
	f.d = &egress.Driver{
		Dir: dir,
		SSHKey: core.SecretResolverFunc(func(name string) ([]byte, error) {
			if name != "node-key" {
				return nil, fmt.Errorf("no secret %q", name)
			}
			return append([]byte(nil), keyPEM...), nil
		}),
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			f.mu.Lock()
			f.dialed = append(f.dialed, addr)
			f.mu.Unlock()
			var nd net.Dialer
			return nd.DialContext(ctx, network, echo.Addr().String())
		},
		AskSSH: func(_ context.Context, agentName, host string) bool {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.asked = append(f.asked, agentName+" "+host)
			return f.allow
		},
		Now: func() time.Time { f.mu.Lock(); defer f.mu.Unlock(); return f.now },
	}
	return f
}

func (f *sshFixture) open(t *testing.T, agentName string, hosts ...string) core.Egress {
	t.Helper()
	eg, err := f.d.Open(context.Background(), agentName, core.EgressPolicy{SSH: &core.SSHReach{
		Hosts: hosts, Key: "node-key", KnownHosts: "web1.example ssh-ed25519 AAAA", Self: "/opt/pao/bin/pao"}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = f.d.Close(agentName) })
	return eg
}

func (f *sshFixture) askedNow() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.asked...)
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

func TestASSHHostATagNamesIsTunnelledUnasked(t *testing.T) {
	f := newSSHFixture(t)
	eg := f.open(t, "a", "web1.example:22", "10.0.0.5:2222")
	assert.Equal(t, http.StatusOK, connect(t, eg.Socket, "web1.example:22"))
	assert.Equal(t, http.StatusOK, connect(t, eg.Socket, "10.0.0.5:2222"))
	assert.Equal(t, []string{"web1.example:22", "10.0.0.5:2222"}, f.dialed)
	assert.Empty(t, f.askedNow())
}

func TestAnotherHostOnPort22IsAskedOnceAndTheAllowHoldsItsWhile(t *testing.T) {
	f := newSSHFixture(t)
	eg := f.open(t, "a", "web1.example:22")
	other := f.open(t, "b")

	assert.Equal(t, http.StatusForbidden, connect(t, eg.Socket, "10.0.0.9:22"), "denied")
	assert.Equal(t, http.StatusForbidden, connect(t, eg.Socket, "10.0.0.9:22"), "a deny is not kept: asked again")
	assert.Len(t, f.askedNow(), 2)

	f.allow = true
	assert.Equal(t, http.StatusOK, connect(t, eg.Socket, "10.0.0.9:22"))
	f.allow = false
	assert.Equal(t, http.StatusOK, connect(t, eg.Socket, "10.0.0.9:22"), "held, not asked again")
	f.now = f.now.Add(egress.SSHGrant - time.Second)
	assert.Equal(t, http.StatusOK, connect(t, eg.Socket, "10.0.0.9:22"), "still held")
	assert.Len(t, f.askedNow(), 3)
	assert.Equal(t, http.StatusForbidden, connect(t, other.Socket, "10.0.0.9:22"), "for that agent alone")
	assert.Equal(t, http.StatusForbidden, connect(t, eg.Socket, "10.0.0.8:22"), "and that host alone")
	f.now = f.now.Add(2 * time.Second)
	assert.Equal(t, http.StatusForbidden, connect(t, eg.Socket, "10.0.0.9:22"), "asked again once its while is over")
	assert.Equal(t, []string{"a 10.0.0.9", "a 10.0.0.9", "a 10.0.0.9", "b 10.0.0.9", "a 10.0.0.8", "a 10.0.0.9"}, f.askedNow())
	assert.Equal(t, []string{"10.0.0.9:22", "10.0.0.9:22", "10.0.0.9:22"}, f.dialed)
}

func TestAnyOtherPortIsRefusedUnasked(t *testing.T) {
	f := newSSHFixture(t)
	f.allow = true
	eg := f.open(t, "a", "web1.example:22")
	assert.Equal(t, http.StatusForbidden, connect(t, eg.Socket, "web1.example:2222"))
	assert.Equal(t, http.StatusForbidden, connect(t, eg.Socket, "10.0.0.9:80"))
	assert.Empty(t, f.askedNow())

	plain, err := f.d.Open(context.Background(), "plain", core.EgressPolicy{Pass: []string{"api.model.example"}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = f.d.Close("plain") })
	assert.Equal(t, http.StatusForbidden, connect(t, plain.Socket, "web1.example:22"), "no ssh where the policy carries none")
	assert.Empty(t, f.askedNow())
	assert.Empty(t, plain.SSHDir)
	assert.Empty(t, f.dialed)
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
	assert.Equal(t, "web1.example ssh-ed25519 AAAA\n", string(kh))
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
	require.Len(t, keys, 1)
	assert.Equal(t, f.pub.Marshal(), keys[0].Marshal())
	sig, err := ag.Sign(f.pub, []byte("data"))
	require.NoError(t, err)
	assert.NoError(t, f.pub.Verify([]byte("data"), sig))

	_, other, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	assert.Error(t, ag.Add(agent.AddedKey{PrivateKey: other}), "nothing added")
	assert.Error(t, ag.RemoveAll(), "nothing taken")
	assert.Error(t, ag.Lock([]byte("x")))
	keys, err = ag.List()
	require.NoError(t, err)
	assert.Len(t, keys, 1)

	require.NoError(t, f.d.Close("a"))
	assert.NoDirExists(t, eg.SSHDir)
}

func TestAnSSHPolicyIsChecked(t *testing.T) {
	f := newSSHFixture(t)
	for name, s := range map[string]core.SSHReach{
		"host with no port": {Hosts: []string{"web1.example"}, Key: "node-key", Self: "/p"},
		"upper case":        {Hosts: []string{"Web1.example:22"}, Key: "node-key", Self: "/p"},
		"no key":            {Key: "", Self: "/p"},
		"relative self":     {Key: "node-key", Self: "pao"},
		"unknown key":       {Key: "other", Self: "/p"},
	} {
		_, err := f.d.Open(context.Background(), "a", core.EgressPolicy{SSH: &s})
		assert.Error(t, err, name)
		_ = f.d.Close("a")
	}
}

func TestCheckSSHHost(t *testing.T) {
	for in, want := range map[string]string{
		"web1.example":      "web1.example:22",
		"web1.example:2222": "web1.example:2222",
		"192.168.1.9":       "192.168.1.9:22",
		"192.168.1.9:22":    "192.168.1.9:22",
		"[fd00::9]:22":      "[fd00::9]:22",
		"fd00::9":           "[fd00::9]:22",
	} {
		got, err := egress.CheckSSHHost(in)
		require.NoError(t, err, in)
		assert.Equal(t, want, got, in)
	}
	for _, in := range []string{"", "web1", "Web1.example", "web1.example:0", "web1.example:70000", "web1.example:x", "web1.example:022", "*.example", "user@web1.example"} {
		_, err := egress.CheckSSHHost(in)
		assert.Error(t, err, in)
	}
}

func TestADriverThatResolvesNoSSHKeyGivesNoSSH(t *testing.T) {
	f := newSSHFixture(t)
	f.d.Secrets, f.d.SSHKey = f.d.SSHKey, nil
	_, err := f.d.Open(context.Background(), "a", core.EgressPolicy{SSH: &core.SSHReach{Key: "node-key", Self: "/opt/pao/bin/pao"}})
	t.Cleanup(func() { _ = f.d.Close("a") })
	require.ErrorContains(t, err, "resolves no ssh key", "Secrets is never asked for the key")
}
