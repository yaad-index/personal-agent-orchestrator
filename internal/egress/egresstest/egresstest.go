// Package egresstest is the contract any Connectivity driver passes (ADR-0039):
// a host a secret is for gets the real value while the agent holds only the
// placeholder, an echo of the value never reaches the agent, a tunnelled host
// is reached untouched by default, and the value never
// appears in what the driver logs.
package egresstest

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/proxy"
	"github.com/yaad-index/personal-agent-orchestrator/internal/testdir"
)

// Fixture is what the contract hands a driver under test. Every upstream host
// in the contract is a name under .test that Dial sends to one local server.
type Fixture struct {
	Dir string
	// Secrets resolves the contract's secrets.
	Secrets core.SecretResolver
	// Dial reaches the contract's upstream for any host.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
	// UpstreamRoots verifies the upstream's certificate.
	UpstreamRoots *x509.CertPool
	// SystemBundle is the file of roots the agent's trust starts from; it
	// holds the upstream's root, so a tunnelled host verifies.
	SystemBundle string
	// Log is where the driver writes what it logs.
	Log io.Writer
	// Carries gives the tags an agent carries now.
	Carries func(agent string) []string
	// Answered is told of each response to a call a secret was filled into.
	Answered func(proxy.Answer)
}

// answer is one response the driver told Fixture.Answered of.
type answer struct {
	agent, secret, host string
	status              int
}

// The secret values the contract resolves. ValueB ends in a newline, as a
// secret held in a file does.
const (
	pathValue = "123456:example/part?# +%"
	ValueA    = "real-value-aaaa-0123456789"
	ValueB    = "real-value-bbbb-9876543210\n"
)

// Run checks the contract against the driver newDriver builds from a Fixture.
func Run(t *testing.T, newDriver func(t *testing.T, f Fixture) core.Connectivity) {
	up := startUpstream(t, nil)
	var logBuf syncBuffer
	var carriedMu sync.Mutex
	carried := map[string][]string{}
	var answersMu sync.Mutex
	var answers []answer
	var told []proxy.Answer
	answered := func() []answer {
		answersMu.Lock()
		defer answersMu.Unlock()
		out := answers
		answers, told = nil, nil
		return out
	}
	toldInFull := func() []proxy.Answer {
		answersMu.Lock()
		defer answersMu.Unlock()
		out := told
		answers, told = nil, nil
		return out
	}
	f := Fixture{
		Answered: func(a proxy.Answer) {
			answersMu.Lock()
			answers = append(answers, answer{a.Agent, a.Secret, a.Host, a.Status})
			told = append(told, a)
			answersMu.Unlock()
		},
		Carries: func(agent string) []string {
			carriedMu.Lock()
			defer carriedMu.Unlock()
			return carried[agent]
		},
		Dir: testdir.Short(t),
		Secrets: core.SecretResolverFunc(func(name string) ([]byte, error) {
			switch name {
			case "path":
				return []byte(pathValue), nil
			case "a":
				return []byte(ValueA), nil
			case "b":
				return []byte(ValueB), nil
			}
			return nil, fmt.Errorf("no secret %q", name)
		}),
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, up.addr)
		},
		UpstreamRoots: up.roots,
		SystemBundle:  up.rootFile,
		Log:           &logBuf,
	}
	drv := newDriver(t, f)
	policy := core.EgressPolicy{
		Pass: []string{"pass.test"},
		Inject: []core.InjectRule{
			{Secret: "a", Hosts: []string{"a.test", "a2.test"}, Env: "TOKEN_A"},
			{Secret: "b", Hosts: []string{"b.test"}, Env: "TOKEN_B"},
		},
	}
	eg, err := drv.Open(context.Background(), "agent-1", policy)
	require.NoError(t, err)
	t.Cleanup(func() { _ = drv.Close("agent-1") })
	env := envMap(eg.Env)
	phA, phB := env["TOKEN_A"], env["TOKEN_B"]
	require.NotEmpty(t, phA)
	require.NotEmpty(t, phB)
	assert.NotContains(t, phA, strings.TrimSpace(ValueA))
	client := agentClient(t, eg, env)

	t.Run("a token embedded in a path segment authenticates without a header", func(t *testing.T) {
		got := up.get(t, client, "https://a.test/bot"+phA+"/getMe", "Accept", "application/json")
		require.Equal(t, http.StatusOK, got.status)
		assert.Equal(t, "/bot"+ValueA+"/getMe", got.seen)
		assert.JSONEq(t, `{"ok":true}`, got.body)
	})
	t.Run("a path alone selects the secret and its echoes are scrubbed", func(t *testing.T) {
		eg, err := drv.Open(context.Background(), "path", core.EgressPolicy{Inject: []core.InjectRule{
			{Secret: "path", Hosts: []string{"a.test"}, Env: "TOKEN"},
		}})
		require.NoError(t, err)
		defer func() { _ = drv.Close("path") }()
		env := envMap(eg.Env)
		ph := env["TOKEN"]
		require.NotEmpty(t, ph)
		c := agentClient(t, eg, env)
		escaped := url.PathEscape(pathValue)
		suffix := "/getMe/keep%2Fslash?query=" + ph
		answered()
		got := up.get(t, c, "https://a.test/bot%70"+ph[1:]+suffix, "Accept", "application/json")
		require.Equal(t, http.StatusOK, got.status)
		assert.Equal(t, "/bot"+escaped+suffix, got.seen)
		assert.Equal(t, "/bot"+ph+"/getMe/keep/slash /bot"+ph+suffix, got.body)
		assert.Equal(t, "/bot"+ph+suffix, got.header)
		assert.Equal(t, got.header, got.trailer)
		assert.Equal(t, []answer{{"path", "path", "a.test", http.StatusOK}}, answered())
		assert.NotContains(t, logBuf.String(), pathValue)
		assert.NotContains(t, logBuf.String(), escaped)
	})
	t.Run("path and header share one resolution and query alone does not trigger", func(t *testing.T) {
		answered()
		got := up.get(t, client, "https://a.test/bot"+phA+"/"+phA, "Authorization", "Bearer "+phA)
		assert.Equal(t, "/bot"+ValueA+"/"+ValueA+" Bearer "+ValueA, got.seen)
		assert.Equal(t, "/bot"+phA+"/"+phA, got.header)
		assert.Equal(t, []answer{{"agent-1", "a", "a.test", http.StatusOK}}, answered())
		got = up.get(t, client, "https://a.test/bot?token="+phA, "Accept", "application/json")
		assert.Equal(t, "/bot?token="+phA, got.seen)
		assert.Empty(t, answered())
	})
	t.Run("a foreign path placeholder refuses the entire request", func(t *testing.T) {
		got := up.get(t, client, "https://a.test/bot"+phB+"/getMe", "Authorization", "Bearer "+phA)
		assert.Equal(t, http.StatusForbidden, got.status)
		assert.Empty(t, got.seen)
	})
	t.Run("a bearer placeholder is filled on its way out", func(t *testing.T) {
		got := up.get(t, client, "https://a.test/echo", "Authorization", "Bearer "+phA)
		assert.Equal(t, "Bearer "+ValueA, got.seen)
		assert.NotContains(t, got.body, ValueA, "the echo reaches the agent scrubbed")
		assert.Contains(t, got.body, phA)
		assert.NotContains(t, got.header, ValueA, "a header echo reaches the agent scrubbed")
	})
	t.Run("every host of the rule gets it", func(t *testing.T) {
		got := up.get(t, client, "https://a2.test/echo", "Authorization", "token "+phA)
		assert.Equal(t, "token "+ValueA, got.seen)
	})
	t.Run("a file's trailing newline is not sent", func(t *testing.T) {
		got := up.get(t, client, "https://b.test/echo", "X-Api-Key", phB)
		assert.Equal(t, strings.TrimSpace(ValueB), got.seen)
		assert.NotContains(t, got.body, strings.TrimSpace(ValueB))
	})
	t.Run("a basic credential is decoded and filled", func(t *testing.T) {
		cred := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + phA))
		got := up.get(t, client, "https://a.test/echo", "Authorization", "Basic "+cred)
		want := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + ValueA))
		assert.Equal(t, "Basic "+want, got.seen)
	})
	t.Run("a placeholder sent to another secret's host is refused", func(t *testing.T) {
		got := up.get(t, client, "https://a.test/echo", "Authorization", "Bearer "+phB)
		assert.Equal(t, http.StatusForbidden, got.status)
		assert.Empty(t, got.seen, "nothing reached the upstream")
	})
	t.Run("a gzip echo is scrubbed too", func(t *testing.T) {
		got := up.get(t, client, "https://a.test/gzip", "Authorization", "Bearer "+phA)
		assert.Equal(t, http.StatusOK, got.status)
		assert.NotContains(t, got.body, ValueA)
		assert.Contains(t, got.body, phA)
	})
	t.Run("an echo split across writes is scrubbed", func(t *testing.T) {
		got := up.get(t, client, "https://a.test/split", "Authorization", "Bearer "+phA)
		assert.NotContains(t, got.body, ValueA)
		assert.Contains(t, got.body, phA)
	})
	t.Run("an echo in a trailer is scrubbed", func(t *testing.T) {
		got := up.get(t, client, "https://a.test/trailer", "Authorization", "Bearer "+phA)
		assert.Equal(t, "Bearer "+ValueA, got.seen)
		assert.Equal(t, "Bearer "+phA, got.trailer, "the trailer reaches the agent, scrubbed")
	})
	t.Run("a body that cannot be read for an echo is not passed on", func(t *testing.T) {
		got := up.get(t, client, "https://a.test/brotli", "Authorization", "Bearer "+phA)
		assert.Equal(t, http.StatusBadGateway, got.status)
		assert.NotContains(t, got.body, "unreadable-body")
	})
	t.Run("each answer to a call a secret was filled into is told, a refusal too", func(t *testing.T) {
		answered()
		got := up.get(t, client, "https://a.test/refuse", "Authorization", "Bearer "+phA)
		assert.Equal(t, http.StatusUnauthorized, got.status, "the refusal reaches the agent")
		assert.Equal(t, "Bearer "+ValueA, got.seen)
		up.get(t, client, "https://b.test/echo", "X-Api-Key", phB)
		up.get(t, client, "https://a.test/echo", "Authorization", "Bearer none")
		up.get(t, client, "https://pass.test/echo", "Authorization", "Bearer "+phA)
		assert.Equal(t, []answer{{"agent-1", "a", "a.test", http.StatusUnauthorized}, {"agent-1", "b", "b.test", http.StatusOK}}, answered(),
			"by the secret's name; a call nothing was filled into, and a tunnel, tell nothing")
		assert.NotContains(t, logBuf.String(), strings.TrimSpace(ValueA))
	})
	t.Run("a 401 that refuses the form a secret was sent in, not the secret, is told as such", func(t *testing.T) {
		// A Git push sequence against a host that takes a token only as Basic
		// (#1059): the token sent as Bearer is refused with a Basic challenge,
		// a bare request is challenged, and the token as Basic is accepted.
		answered()
		target := "https://a.test/git/info/refs?service=git-receive-pack&k=" + phA
		got := up.get(t, client, target, "Authorization", "Bearer "+phA)
		assert.Equal(t, http.StatusUnauthorized, got.status)
		up.get(t, client, target, "Accept", "*/*")
		cred := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + phA))
		got = up.get(t, client, target, "Authorization", "Basic "+cred)
		assert.Equal(t, http.StatusOK, got.status)
		up.get(t, client, "https://a.test/refuse", "Authorization", "Bearer "+phA)
		up.get(t, client, "https://a.test/realm-names-bearer", "Authorization", "Bearer "+phA)
		up.get(t, client, "https://a.test/basic-and-bearer", "Authorization", "Bearer "+phA)
		assert.Equal(t, []proxy.Answer{
			{Agent: "agent-1", Secret: "a", Host: "a.test", Method: http.MethodGet, Path: "/git/info/refs", Status: http.StatusUnauthorized, FormRefused: true},
			{Agent: "agent-1", Secret: "a", Host: "a.test", Method: http.MethodGet, Path: "/git/info/refs", Status: http.StatusOK},
			{Agent: "agent-1", Secret: "a", Host: "a.test", Method: http.MethodGet, Path: "/refuse", Status: http.StatusUnauthorized},
			{Agent: "agent-1", Secret: "a", Host: "a.test", Method: http.MethodGet, Path: "/realm-names-bearer", Status: http.StatusUnauthorized, FormRefused: true},
			{Agent: "agent-1", Secret: "a", Host: "a.test", Method: http.MethodGet, Path: "/basic-and-bearer", Status: http.StatusUnauthorized},
		}, toldInFull(), "the path is told without its query; a challenge for the scheme sent is a refusal of the secret, "+
			"and a scheme named only inside a quoted realm is not offered")
	})
	t.Run("a tunnelled host is reached untouched", func(t *testing.T) {
		got := up.get(t, client, "https://pass.test/echo", "Authorization", "Bearer "+phA)
		assert.Equal(t, "Bearer "+phA, got.seen, "nothing is filled into a tunnel")
		require.NotNil(t, got.tls)
		assert.Equal(t, up.rootName, got.tls.PeerCertificates[0].Issuer.CommonName, "the agent sees the host's own certificate")
	})
	t.Run("an unlisted host passes without injection", func(t *testing.T) {
		got := up.get(t, client, "https://other.test/echo", "Authorization", "Bearer "+phA)
		assert.Equal(t, "Bearer "+phA, got.seen)
	})
	t.Run("a port other than 443 passes", func(t *testing.T) {
		c, err := net.Dial("unix", eg.Socket)
		require.NoError(t, err)
		defer func() { _ = c.Close() }()
		_, err = io.WriteString(c, "CONNECT a.test:8443 HTTP/1.1\r\nHost: a.test:8443\r\n\r\n")
		require.NoError(t, err)
		assert.Contains(t, readLine(t, c), "200")
	})
	t.Run("nothing logged carries a value", func(t *testing.T) {
		logged := logBuf.String()
		assert.NotEmpty(t, logged)
		assert.NotContains(t, logged, ValueA)
		assert.NotContains(t, logged, strings.TrimSpace(ValueB))
		assert.NotContains(t, logged, base64.StdEncoding.EncodeToString([]byte("x-access-token:"+ValueA)))
	})
	t.Run("an agent with an open policy cannot open another", func(t *testing.T) {
		_, err := drv.Open(context.Background(), "agent-1", core.EgressPolicy{})
		assert.Error(t, err)
	})
	t.Run("a policy with no secret sets no trust", func(t *testing.T) {
		eg2, err := drv.Open(context.Background(), "agent-2", core.EgressPolicy{Pass: []string{"pass.test"}})
		require.NoError(t, err)
		defer func() { _ = drv.Close("agent-2") }()
		env2 := envMap(eg2.Env)
		assert.Empty(t, env2["SSL_CERT_FILE"])
		assert.Empty(t, env2["NODE_EXTRA_CA_CERTS"])
		assert.NotEmpty(t, env2["HTTPS_PROXY"])
	})
	t.Run("loopback is reached directly, not through the proxy", func(t *testing.T) {
		for _, v := range []string{"NO_PROXY", "no_proxy"} {
			assert.Contains(t, strings.Split(env[v], ","), "127.0.0.1", v)
			assert.Contains(t, strings.Split(env[v], ","), "localhost", v)
		}
	})
	t.Run("a policy that does not hold together is refused", func(t *testing.T) {
		for name, p := range map[string]core.EgressPolicy{
			"a host on both lists": {Pass: []string{"a.test"}, Inject: []core.InjectRule{{Secret: "a", Hosts: []string{"a.test"}, Env: "T"}}},
			"a wildcard host":      {Pass: []string{"*.test"}},
			"a host with a port":   {Pass: []string{"x.test:443"}},
			"a reserved variable":  {Inject: []core.InjectRule{{Secret: "a", Hosts: []string{"x.test"}, Env: "HTTPS_PROXY"}}},
			"a rule with no host":  {Inject: []core.InjectRule{{Secret: "a", Env: "T"}}},
			"one variable for two secrets with no tags": {Inject: []core.InjectRule{
				{Secret: "a", Hosts: []string{"x.test"}, Env: "T"}, {Secret: "b", Hosts: []string{"x.test"}, Env: "T"}}},
			"one variable for two secrets sharing a tag": {Inject: []core.InjectRule{
				{Secret: "a", Hosts: []string{"x.test"}, Env: "T", Tags: []string{"u1", "ops"}}, {Secret: "b", Hosts: []string{"x.test"}, Env: "T", Tags: []string{"ops"}}}},
		} {
			_, err := drv.Open(context.Background(), "agent-3", p)
			assert.Error(t, err, name)
			_ = drv.Close("agent-3")
		}
	})
	t.Run("two secrets may share a host; the placeholder says which is put in", func(t *testing.T) {
		eg, err := drv.Open(context.Background(), "shared", core.EgressPolicy{Inject: []core.InjectRule{
			{Secret: "a", Hosts: []string{"x.test"}, Env: "TA"},
			{Secret: "b", Hosts: []string{"x.test"}, Env: "TB"},
		}})
		require.NoError(t, err)
		defer func() { _ = drv.Close("shared") }()
		env := envMap(eg.Env)
		c := agentClient(t, eg, env)
		assert.Equal(t, "Bearer "+ValueA, up.get(t, c, "https://x.test/echo", "Authorization", "Bearer "+env["TA"]).seen)
		assert.Equal(t, strings.TrimSpace(ValueB), up.get(t, c, "https://x.test/echo", "X-Api-Key", env["TB"]).seen)
		assert.Equal(t, "Bearer none", up.get(t, c, "https://x.test/echo", "Authorization", "Bearer none").seen, "a call with no placeholder goes out untouched")
	})
	t.Run("a secret that cannot be resolved fails the request, not the launch", func(t *testing.T) {
		eg, err := drv.Open(context.Background(), "unknown", core.EgressPolicy{Inject: []core.InjectRule{{Secret: "nope", Hosts: []string{"x.test"}, Env: "T"}}})
		require.NoError(t, err)
		defer func() { _ = drv.Close("unknown") }()
		env := envMap(eg.Env)
		got := up.get(t, agentClient(t, eg, env), "https://x.test/echo", "Authorization", "Bearer "+env["T"])
		assert.Equal(t, http.StatusBadGateway, got.status)
		assert.Empty(t, got.seen, "nothing reached the upstream")
	})
	t.Run("a secret with tags is put in only while the agent carries one, read at each request", func(t *testing.T) {
		eg, err := drv.Open(context.Background(), "tagged", core.EgressPolicy{Inject: []core.InjectRule{{Secret: "a", Hosts: []string{"x.test"}, Env: "T", Tags: []string{"review", "ops"}}}})
		require.NoError(t, err)
		defer func() { _ = drv.Close("tagged") }()
		env := envMap(eg.Env)
		c := agentClient(t, eg, env)
		got := up.get(t, c, "https://x.test/echo", "Authorization", "Bearer "+env["T"])
		assert.Equal(t, http.StatusForbidden, got.status, "it carries none")
		assert.Empty(t, got.seen)
		carriedMu.Lock()
		carried["tagged"] = []string{"ops"}
		carriedMu.Unlock()
		assert.Equal(t, "Bearer "+ValueA, up.get(t, c, "https://x.test/echo", "Authorization", "Bearer "+env["T"]).seen, "granted: at once, no relaunch")
		carriedMu.Lock()
		carried["tagged"] = nil
		carriedMu.Unlock()
		denied := up.get(t, c, "https://x.test/bot"+env["T"]+"/getMe", "Accept", "application/json")
		assert.Equal(t, http.StatusForbidden, denied.status)
		assert.Empty(t, denied.seen)
		assert.Equal(t, http.StatusForbidden, up.get(t, c, "https://x.test/echo", "Authorization", "Bearer "+env["T"]).status, "revoked: at once")
	})
	t.Run("secrets sharing a variable under different tags: the one the agent carries now is put in", func(t *testing.T) {
		shared := core.EgressPolicy{Inject: []core.InjectRule{
			{Secret: "a", Hosts: []string{"x.test"}, Env: "T", Tags: []string{"u1"}},
			{Secret: "b", Hosts: []string{"x.test", "a.test"}, Env: "T", Tags: []string{"u2"}},
		}}
		set := func(tags ...string) {
			carriedMu.Lock()
			carried["per-user"] = tags
			carriedMu.Unlock()
		}
		set("u1", "u2")
		_, err := drv.Open(context.Background(), "per-user", shared)
		require.Error(t, err, "an agent carrying both is refused at launch")
		_ = drv.Close("per-user")
		set()
		eg, err := drv.Open(context.Background(), "per-user", shared)
		require.NoError(t, err, "an agent carrying neither still launches")
		defer func() { _ = drv.Close("per-user") }()
		n := 0
		for _, kv := range eg.Env {
			if strings.HasPrefix(kv, "T=") {
				n++
			}
		}
		assert.Equal(t, 1, n, "the variable is set once")
		env := envMap(eg.Env)
		c := agentClient(t, eg, env)
		get := func(host string) result {
			return up.get(t, c, "https://"+host+"/echo", "Authorization", "Bearer "+env["T"])
		}
		got := get("x.test")
		assert.Equal(t, http.StatusForbidden, got.status, "it carries neither")
		assert.Empty(t, got.seen)
		set("u1")
		answered()
		assert.Equal(t, "Bearer "+ValueA, get("x.test").seen)
		assert.Equal(t, []answer{{"per-user", "a", "x.test", http.StatusOK}}, answered(), "one secret put in, told once")
		set("u2")
		assert.Equal(t, "Bearer "+strings.TrimSpace(ValueB), get("x.test").seen, "granted the other: at once, no relaunch")
		assert.Equal(t, "Bearer "+strings.TrimSpace(ValueB), get("a.test").seen, "a host only the carried secret names")
		set("u1")
		got = get("a.test")
		assert.Equal(t, http.StatusForbidden, got.status, "a host only the other secret names")
		assert.Empty(t, got.seen)
		set("u1", "u2")
		got = get("x.test")
		assert.Equal(t, http.StatusForbidden, got.status, "both carried at once: neither is put in")
		assert.Empty(t, got.seen)
	})
	t.Run("a secret with no tags shares its variable with a tagged one only for agents without the tag", func(t *testing.T) {
		mixed := core.EgressPolicy{Inject: []core.InjectRule{
			{Secret: "a", Hosts: []string{"x.test"}, Env: "T"},
			{Secret: "b", Hosts: []string{"x.test"}, Env: "T", Tags: []string{"u3"}},
		}}
		eg, err := drv.Open(context.Background(), "untagged", mixed)
		require.NoError(t, err)
		defer func() { _ = drv.Close("untagged") }()
		env := envMap(eg.Env)
		assert.Equal(t, "Bearer "+ValueA, up.get(t, agentClient(t, eg, env), "https://x.test/echo", "Authorization", "Bearer "+env["T"]).seen)
		carriedMu.Lock()
		carried["holds-u3"] = []string{"u3"}
		carriedMu.Unlock()
		_, err = drv.Open(context.Background(), "holds-u3", mixed)
		require.Error(t, err, "it would be given both")
		_ = drv.Close("holds-u3")
	})
	t.Run("an open policy reaches every host, on loopback, and still puts a secret in", func(t *testing.T) {
		eg, err := drv.Open(context.Background(), "unconfined", core.EgressPolicy{Open: true, Inject: []core.InjectRule{{Secret: "a", Hosts: []string{"a.test"}, Env: "T"}}})
		require.NoError(t, err)
		defer func() { _ = drv.Close("unconfined") }()
		env := envMap(eg.Env)
		assert.Empty(t, eg.Socket)
		assert.True(t, strings.HasPrefix(env["HTTPS_PROXY"], "http://127.0.0.1:"), env["HTTPS_PROXY"])
		assert.Empty(t, env["HTTP_PROXY"], "plain http is not sent to it")
		proxy, err := url.Parse(env["HTTPS_PROXY"])
		require.NoError(t, err)
		c := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
			Proxy:             http.ProxyURL(proxy),
			TLSClientConfig:   &tls.Config{RootCAs: trustPool(t, env), MinVersion: tls.VersionTLS12},
			DisableKeepAlives: true,
		}}
		assert.Equal(t, "Bearer "+ValueA, up.get(t, c, "https://a.test/echo", "Authorization", "Bearer "+env["T"]).seen)
		got := up.get(t, c, "https://anywhere.test/echo", "Authorization", "Bearer x")
		assert.Equal(t, "Bearer x", got.seen, "any other host is tunnelled untouched")
		assert.Equal(t, up.rootName, got.tls.PeerCertificates[0].Issuer.CommonName)
	})
	t.Run("after close the socket is gone", func(t *testing.T) {
		require.NoError(t, drv.Close("agent-1"))
		_, err := net.Dial("unix", eg.Socket)
		assert.Error(t, err)
		require.NoError(t, drv.Close("agent-1"), "closing twice is not an error")
	})
}

func readLine(t *testing.T, c net.Conn) string {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	b := make([]byte, 64)
	n, _ := io.ReadAtLeast(c, b, 12)
	return string(b[:n])
}

func envMap(env []string) map[string]string {
	m := map[string]string{}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		m[k] = v
	}
	return m
}

// agentClient is a client configured from the agent's environment alone, with
// the socket standing in for the route out.
func agentClient(t *testing.T, eg core.Egress, env map[string]string) *http.Client {
	t.Helper()
	proxy, err := url.Parse(env["HTTPS_PROXY"])
	require.NoError(t, err)
	return &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			Proxy: http.ProxyURL(proxy),
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", eg.Socket)
			},
			TLSClientConfig:   &tls.Config{RootCAs: trustPool(t, env), MinVersion: tls.VersionTLS12},
			DisableKeepAlives: true,
		},
	}
}

func trustPool(t *testing.T, env map[string]string) *x509.CertPool {
	t.Helper()
	b, err := os.ReadFile(env["SSL_CERT_FILE"])
	require.NoError(t, err)
	pool := x509.NewCertPool()
	require.True(t, pool.AppendCertsFromPEM(b))
	return pool
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// LookupPublic routes test names to a documentation address. The fixture
// dialer then connects to the local test server without using external DNS.
func LookupPublic(context.Context, string, string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr("192.0.2.1")}, nil
}

// Client returns a client and the environment delivered to the agent.
func Client(t *testing.T, eg core.Egress) (*http.Client, map[string]string) {
	t.Helper()
	env := envMap(eg.Env)
	return agentClient(t, eg, env), env
}
