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

const hostsConf = `secrets:
  - {name: web1-key, file: /dev/null}
hosts:
  deploy@web1: {key: web1-key, known_hosts: "web1 ssh-ed25519 AAAA"}
  deploy@web2: {key: web1-key, port: "2222", shell: bash, known_hosts: "web2 ssh-ed25519 BBBB"}
`

func TestATagNamesTheHostsItReachesAndTheNodeHowToConnect(t *testing.T) {
	cfg, err := loadNode(t, "")
	require.NoError(t, err)
	assert.Empty(t, cfg.Orchestrator.Hosts, "none by default")
	assert.Empty(t, cfg.Orchestrator.ExecTags())

	cfg, err = loadNode(t, hostsConf+`tags:
  pkg:
    exec:
      hosts: [deploy@web1, deploy@web2]
      allow:
        - binary: apt-get
          sudo: root
          subcommands: [update, upgrade]
          flags: [-y]
          options: {-t: [bookworm-*]}
      deny:
        - binary: apt-get
          subcommands: [purge]
  ops:
    tools: [exec]
`)
	require.NoError(t, err)
	o := cfg.Orchestrator
	assert.Equal(t, action.Conn{Key: "web1-key", Shell: "posix", KnownHosts: "web1 ssh-ed25519 AAAA"}, o.Hosts["deploy@web1"], "the default filled in")
	assert.Equal(t, action.Conn{Key: "web1-key", Port: "2222", Shell: "bash", KnownHosts: "web2 ssh-ed25519 BBBB"}, o.Hosts["deploy@web2"])
	sc := o.Tags["pkg"].Exec
	require.NotNil(t, sc)
	assert.Equal(t, []string{"deploy@web1", "deploy@web2"}, sc.Hosts)
	require.Len(t, sc.Allow, 1)
	assert.Equal(t, action.Allow{Binary: "apt-get", Sudo: "root", Subcommands: []string{"update", "upgrade"}, Flags: []string{"-y"}, Options: map[string][]string{"-t": {"bookworm-*"}}}, sc.Allow[0])
	assert.Equal(t, []action.Deny{{Binary: "apt-get", Subcommands: []string{"purge"}}}, sc.Deny)
	assert.Equal(t, []string{"pkg"}, o.ExecTags(), "a tag listing exec names no host")
	assert.Equal(t, []string{"ops", "pkg"}, o.ExecToolTags(), "both carry the tool")
	assert.Nil(t, o.Tags["ops"].Exec)
}

func TestTheRemovedCommandGrantsKeyIsRefusedByName(t *testing.T) {
	for _, conf := range []string{
		"command_grants:\n  web1-pkg: {host: web1, user: deploy}\n",
		"command_grants: {}\n",
		"command_grants:\n",
	} {
		_, err := loadNode(t, conf)
		require.Error(t, err, conf)
		assert.ErrorIs(t, err, ErrRemovedCommandGrants, conf)
		assert.ErrorContains(t, err, "command_grants: this key was removed", conf)
	}
}

func TestABadHostOrScopeIsRefusedAtLoad(t *testing.T) {
	for name, c := range map[string]struct{ yaml, want string }{
		"host name":    {"hosts: {'u@a b': {key: k}}\n", `"a b" is not a host name`},
		"no user":      {"hosts: {web1: {key: k}}\n", "is not user@address"},
		"upper case":   {hostsConf + "  deploy@WEB3: {key: web1-key, known_hosts: \"web3 ssh-ed25519 AAAA\"}\n", "write it as deploy@web3"},
		"no known":     {"secrets: [{name: k, file: /dev/null}]\nhosts: {u@h: {key: k}}\n", "no key is pinned for h"},
		"unknown host": {hostsConf + "tags: {pkg: {exec: {hosts: [deploy@web9]}}}\n", "tags.pkg.exec: hosts: deploy@web9 has no entry under the node's hosts"},
		"no hosts":     {hostsConf + "tags: {pkg: {exec: {allow: [{binary: x}]}}}\n", "tags.pkg.exec: hosts: names no host"},
		"bad rule":     {hostsConf + "tags: {pkg: {exec: {hosts: [deploy@web1], allow: [{}]}}}\n", "allow 1: no binary"},
		"no exec tag":  {"tags: {ops: {tools: [exec]}}\n", `tool "exec" reaches no host`},
		"old tool":     {hostsConf + "tags: {pkg: {exec: {hosts: [deploy@web1]}}, ops: {tools: [exec__pkg]}}\n", "was removed for the one exec tool"},
		"twice":        {hostsConf + "tags: {pkg: {exec: {hosts: [deploy@web1]}, tools: [exec, exec]}}\n", "listed twice"},
	} {
		_, err := loadNode(t, c.yaml)
		require.Error(t, err, name)
		assert.ErrorContains(t, err, c.want, name)
	}
	_, err := loadNode(t, hostsConf+"tags: {pkg: {exec: {hosts: [deploy@web1], allow: [{binary: x, flag: [-y]}]}}}\n")
	assert.ErrorContains(t, err, "field flag not found", "a misspelt field is refused, not ignored")
	_, err = loadNode(t, hostsConf+"tags: {pkg: {exec: {hosts: [deploy@web1]}, tools: [exec], groups: {restart: {level: red, description: restarts it, matches: [{tool: exec, match: reboot}]}}}}\n")
	assert.NoError(t, err, "a tag with an exec block may list the tool, and class its calls")
}

func TestAHostThatIsThisNodeAsPaosOwnUserIsRefused(t *testing.T) {
	self := Node{user: "pao", names: []string{action.LocalHost, "box.lan", "box", "192.168.7.7"}}
	host := func(addr, user string) map[string]action.Conn {
		return map[string]action.Conn{user + "@" + addr: {Key: "k", KnownHosts: addr + " ssh-ed25519 AAAA"}}
	}
	o := Orchestrator{Secrets: []Secret{{Name: "k", File: "/dev/null"}}}
	for _, addr := range []string{"localhost", "box", "box.lan", "127.0.0.1", "127.1.2.3", "a.localhost", "0.0.0.0", "192.168.7.7"} {
		err := validateHosts(host(addr, "pao"), self, o)
		assert.ErrorContains(t, err, "would reach pao's own secrets", addr)
		assert.NoError(t, validateHosts(host(addr, "ops"), self, o), "another user on this node is the host's own fence")
	}
	assert.NoError(t, validateHosts(host("web1", "pao"), self, o), "the same name on another host is another account")
	assert.ErrorContains(t, validateHosts(host("localhost", "ops"), Node{names: []string{action.LocalHost}}, o), "needs pao's own user known")

	for _, addr := range []string{"0", "2130706433", "0x7f000001", "127.1"} {
		assert.ErrorContains(t, validateHosts(host(addr, "pao"), self, o), "dotted IPv4", "%s: another spelling of this node is no host at all", addr)
	}

	// the real node: pao's own user is refused, by name and by its own address
	me := ThisNode()
	require.NotEmpty(t, me.user)
	assert.Error(t, validateHosts(host(action.LocalHost, me.user), me, o))
	addrs, err := net.InterfaceAddrs()
	require.NoError(t, err)
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil {
			assert.ErrorContains(t, validateHosts(host(ipn.IP.String(), me.user), me, o), "own secrets", ipn.IP.String())
		}
	}
}

func TestAHostsKeyIsItsOwnConfiguredCredential(t *testing.T) {
	self := Node{user: "pao", names: []string{action.LocalHost}}
	h := map[string]action.Conn{"deploy@web1": {Key: "k", KnownHosts: "web1 ssh-ed25519 AAAA"}}
	for name, c := range map[string]struct {
		o    Orchestrator
		want string
	}{
		"missing":  {Orchestrator{}, `no secret named "k"`},
		"injected": {Orchestrator{Secrets: []Secret{{Name: "k", Env: "K", Inject: &SecretInject{Hosts: []string{"x"}, Env: "X"}}}}, "injected"},
		"upstream": {Orchestrator{Secrets: []Secret{{Name: "k", Env: "K"}}, MCPUpstreams: []MCPUpstream{{Name: "s", Secret: "k"}}}, "another credential"},
		"provider": {Orchestrator{Secrets: []Secret{{Name: "k", Env: "K"}}, Providers: []Provider{{Name: "p", CredentialSecret: "k"}}}, "another credential"},
	} {
		assert.ErrorContains(t, validateHosts(maps.Clone(h), self, c.o), c.want, name)
	}
	o := Orchestrator{Secrets: []Secret{{Name: "k", Env: "K"}}, Hosts: h}
	require.NoError(t, validateHosts(maps.Clone(h), self, o))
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
	assert.ErrorContains(t, err, "pao's own exec tool's")
}

func TestLocalIPIsTheNodeLoopbackOrUnspecified(t *testing.T) {
	n := Node{user: "pao", names: []string{action.LocalHost, "192.168.7.7"}}
	for ip, want := range map[string]bool{"127.0.0.1": true, "127.9.9.9": true, "::1": true, "0.0.0.0": true, "::": true, "192.168.7.7": true, "10.0.0.7": false, "2001:db8::1": false} {
		assert.Equal(t, want, n.LocalIP(net.ParseIP(ip)), ip)
	}
	assert.Equal(t, "pao", n.User())
}

func TestTheRemovedGovernorKeyIsRefusedByName(t *testing.T) {
	for _, conf := range []string{
		"governor:\n  agent: a\n  prefix: /ask\n",
		"governor: {}\n",
		"governor:\n",
	} {
		_, err := loadNode(t, conf)
		require.Error(t, err, conf)
		assert.ErrorIs(t, err, ErrRemovedGovernor, conf)
		assert.ErrorContains(t, err, "governor: this key was removed", conf)
	}
	_, err := loadNode(t, "")
	require.NoError(t, err, "a node with no governor key loads")
}
