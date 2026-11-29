package config

import (
	"maps"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
)

func loadNode(t *testing.T, extra string) (*Config, error) {
	t.Helper()
	dir := t.TempDir()
	write(t, filepath.Join(dir, "pao.yaml"), "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n"+extra)
	write(t, filepath.Join(dir, "profiles", "a.yaml"), "name: a\nbackend: claude-code\n"+startup)
	return Load(filepath.Join(dir, "pao.yaml"))
}

func TestCommandGrantsAreReadByTag(t *testing.T) {
	cfg, err := loadNode(t, "")
	require.NoError(t, err)
	assert.Empty(t, cfg.Orchestrator.CommandGrants, "none by default")

	cfg, err = loadNode(t, `secrets:
  - {name: web1-key, file: /dev/null}
command_grants:
  web1-pkg:
    host: web1
    user: deploy
    key: web1-key
    known_hosts: "web1 ssh-ed25519 AAAA"
    allow:
      - binary: apt-get
        sudo: root
        subcommands: [update, upgrade]
        flags: [-y]
        options: {-t: [bookworm-*]}
    deny:
      - binary: apt-get
        subcommands: [purge]
`)
	require.NoError(t, err)
	g := cfg.Orchestrator.CommandGrants["web1-pkg"]
	assert.Equal(t, "web1", g.Host)
	assert.Equal(t, "posix", g.Shell, "the default filled in")
	require.Len(t, g.Allow, 1)
	assert.Equal(t, action.Allow{Binary: "apt-get", Sudo: "root", Subcommands: []string{"update", "upgrade"}, Flags: []string{"-y"}, Options: map[string][]string{"-t": {"bookworm-*"}}}, g.Allow[0])
	assert.Equal(t, []action.Deny{{Binary: "apt-get", Subcommands: []string{"purge"}}}, g.Deny)
}

func TestABadGrantIsRefusedAtLoad(t *testing.T) {
	for name, c := range map[string]struct{ yaml, want string }{
		"tag":  {"command_grants: {Bad: {host: h, user: u}}\n", `tag "Bad"`},
		"host": {"command_grants: {t: {host: 'a b', user: u}}\n", "t: host"},
	} {
		_, err := loadNode(t, c.yaml)
		require.Error(t, err, name)
		assert.ErrorContains(t, err, "command_grants", name)
		assert.ErrorContains(t, err, c.want, name)
	}
	_, err := loadNode(t, "command_grants: {t: {host: h, user: u, allow: [{binary: x, flag: [-y]}]}}\n")
	assert.ErrorContains(t, err, "field flag not found", "a misspelt field is refused, not ignored")
}

func TestAGrantToThisNodeAsPaosOwnUserIsRefused(t *testing.T) {
	self := Node{user: "pao", names: []string{action.LocalHost, "box.lan", "box", "192.168.7.7"}}
	grant := func(host, user string) map[string]action.Grant {
		return map[string]action.Grant{"t": {Host: host, User: user, Key: "k", KnownHosts: host + " ssh-ed25519 AAAA"}}
	}
	o := Orchestrator{Secrets: []Secret{{Name: "k", File: "/dev/null"}}}
	for _, host := range []string{"localhost", "LOCALHOST", "localhost.", "box", "box.lan", "box.lan.", "127.0.0.1", "127.1.2.3", "a.localhost", "0.0.0.0", "192.168.7.7"} {
		err := validateGrants(grant(host, "pao"), self, o)
		assert.ErrorContains(t, err, "would reach pao's own secrets", host)
		assert.NoError(t, validateGrants(grant(host, "ops"), self, o), "another user on this node is the host's own fence")
	}
	assert.NoError(t, validateGrants(grant("web1", "pao"), self, o), "the same name on another host is another account")
	assert.ErrorContains(t, validateGrants(grant("localhost", "ops"), Node{names: []string{action.LocalHost}}, o), "needs pao's own user known")

	for _, host := range []string{"::1", "0", "2130706433", "0x7f000001", "127.1"} {
		assert.ErrorContains(t, validateGrants(grant(host, "pao"), self, o), "dotted IPv4", "%s: another spelling of this node is no host at all", host)
	}

	// the real node: pao's own user is refused, by name and by its own address
	me := ThisNode()
	require.NotEmpty(t, me.user)
	assert.Error(t, validateGrants(grant(action.LocalHost, me.user), me, o))
	addrs, err := net.InterfaceAddrs()
	require.NoError(t, err)
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil {
			assert.ErrorContains(t, validateGrants(grant(ipn.IP.String(), me.user), me, o), "own secrets", ipn.IP.String())
		}
	}
}

func TestAGrantsKeyIsItsOwnConfiguredCredential(t *testing.T) {
	self := Node{user: "pao", names: []string{action.LocalHost}}
	g := map[string]action.Grant{"t": {Host: "web1", User: "deploy", Key: "k", KnownHosts: "web1 ssh-ed25519 AAAA"}}
	for name, c := range map[string]struct {
		o    Orchestrator
		want string
	}{
		"missing":  {Orchestrator{}, `no secret named "k"`},
		"injected": {Orchestrator{Secrets: []Secret{{Name: "k", Env: "K", Inject: &SecretInject{Hosts: []string{"x"}, Env: "X"}}}}, "injected"},
		"upstream": {Orchestrator{Secrets: []Secret{{Name: "k", Env: "K"}}, MCPUpstreams: []MCPUpstream{{Name: "s", Secret: "k"}}}, "another credential"},
		"provider": {Orchestrator{Secrets: []Secret{{Name: "k", Env: "K"}}, Providers: []Provider{{Name: "p", CredentialSecret: "k"}}}, "another credential"},
	} {
		assert.ErrorContains(t, validateGrants(maps.Clone(g), self, c.o), c.want, name)
	}
	o := Orchestrator{Secrets: []Secret{{Name: "k", Env: "K"}}, CommandGrants: g}
	require.NoError(t, validateGrants(maps.Clone(g), self, o))
	assert.True(t, o.BoundToGrant("k"))
	assert.False(t, o.BoundToGrant("other"))
	assert.False(t, o.BoundToGrant(""))
}

func TestExecCapsAreReadAndMustBePositive(t *testing.T) {
	cfg, err := loadNode(t, "")
	require.NoError(t, err)
	assert.Zero(t, cfg.Orchestrator.Gate.Exec, "zero takes the runner's defaults")
	cfg, err = loadNode(t, "gate:\n  exec: {timeout: 2m, max_output: 4096, concurrent: 2}\n")
	require.NoError(t, err)
	assert.Equal(t, ExecCaps{Timeout: 2 * time.Minute, MaxOutput: 4096, Concurrent: 2}, cfg.Orchestrator.Gate.Exec)
	for _, bad := range []string{"{timeout: -1s}", "{max_output: -1}", "{concurrent: -1}"} {
		_, err = loadNode(t, "gate:\n  exec: "+bad+"\n")
		assert.ErrorContains(t, err, "gate.exec caps must be positive", bad)
	}
}

func TestNoUpstreamServerMayBeNamedExec(t *testing.T) {
	_, err := loadNode(t, "mcp_upstreams:\n  - name: exec\n    url: https://mcp.example/mcp\n    tools:\n      q: {}\n")
	assert.ErrorContains(t, err, "pao's own, for the command grants' tools")
}

func TestLocalIPIsTheNodeLoopbackOrUnspecified(t *testing.T) {
	n := Node{user: "pao", names: []string{action.LocalHost, "192.168.7.7"}}
	for ip, want := range map[string]bool{"127.0.0.1": true, "127.9.9.9": true, "::1": true, "0.0.0.0": true, "::": true, "192.168.7.7": true, "10.0.0.7": false, "2001:db8::1": false} {
		assert.Equal(t, want, n.LocalIP(net.ParseIP(ip)), ip)
	}
	assert.Equal(t, "pao", n.User())
}
