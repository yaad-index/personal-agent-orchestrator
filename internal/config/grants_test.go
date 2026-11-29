package config

import (
	"net"
	"path/filepath"
	"testing"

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

	cfg, err = loadNode(t, `command_grants:
  web1-pkg:
    host: web1
    user: deploy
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
	self := node{user: "pao", names: []string{action.LocalHost, "box.lan", "box", "192.168.7.7"}}
	grant := func(host, user string) map[string]action.Grant {
		return map[string]action.Grant{"t": {Host: host, User: user}}
	}
	for _, host := range []string{"localhost", "LOCALHOST", "localhost.", "box", "box.lan", "box.lan.", "127.0.0.1", "127.1.2.3", "a.localhost", "0.0.0.0", "192.168.7.7"} {
		err := validateGrants(grant(host, "pao"), self)
		assert.ErrorContains(t, err, "would reach pao's own secrets", host)
		assert.NoError(t, validateGrants(grant(host, "ops"), self), "another user on this node is the host's own fence")
	}
	assert.NoError(t, validateGrants(grant("web1", "pao"), self), "the same name on another host is another account")
	assert.ErrorContains(t, validateGrants(grant("localhost", "ops"), node{names: []string{action.LocalHost}}), "needs pao's own user known")

	for _, host := range []string{"::1", "0", "2130706433", "0x7f000001", "127.1"} {
		assert.ErrorContains(t, validateGrants(grant(host, "pao"), self), "dotted IPv4", "%s: another spelling of this node is no host at all", host)
	}

	// the real node: pao's own user is refused, by name and by its own address
	me := thisNode()
	require.NotEmpty(t, me.user)
	assert.Error(t, validateGrants(grant(action.LocalHost, me.user), me))
	addrs, err := net.InterfaceAddrs()
	require.NoError(t, err)
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil {
			assert.ErrorContains(t, validateGrants(grant(ipn.IP.String(), me.user), me), "own secrets", ipn.IP.String())
		}
	}
}
