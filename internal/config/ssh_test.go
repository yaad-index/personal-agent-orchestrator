package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

const sshConf = `secrets:
  - {name: web1-key, file: /dev/null}
  - {name: services-ssh, file: /dev/null}
  - {name: monitor-ssh, file: /dev/null}
hosts:
  deploy@web1: {key: web1-key, known_hosts: "web1 ssh-ed25519 AAAA"}
ssh:
  keys:
    services: {secret: services-ssh}
    monitor: {secret: monitor-ssh}
  known_hosts: "192.168.1.9 ssh-ed25519 CCCC"
`

func TestATagNamesTheKeyForEachSSHHost(t *testing.T) {
	cfg, err := loadNode(t, sshConf+`tags:
  lab:
    ssh:
      - {host: 192.168.1.9, key: services}
      - {host: "web3.example:2222", key: monitor}
  more:
    ssh:
      - {host: "192.168.1.9:22", key: services}
      - {host: nas.example, key: services}
`)
	require.NoError(t, err)
	o := cfg.Orchestrator
	assert.Equal(t, map[string]string{"192.168.1.9:22": "services", "web3.example:2222": "monitor"}, o.SSHHosts([]string{"lab"}), "a key per host, address:port")
	assert.Equal(t, map[string]string{"192.168.1.9:22": "services", "nas.example:22": "services"}, o.SSHHosts([]string{"more"}), "two tags share a key, for one host and for another")
	assert.Equal(t, map[string]string{"192.168.1.9:22": "services", "nas.example:22": "services", "web3.example:2222": "monitor"},
		o.SSHHosts([]string{"lab", "more", "none"}), "an agent with two tags reaches each host with its own key")
	assert.Empty(t, o.SSHHosts(nil))
	out, err := yaml.Marshal(o.SSH)
	require.NoError(t, err)
	assert.NotContains(t, string(out), "key:", "the removed ssh.key is never written back out")
	assert.Equal(t, "192.168.1.9 ssh-ed25519 CCCC\nweb1 ssh-ed25519 AAAA", o.SSHKnownHosts(), "its own and every exec host's")
	secret, ok := o.SSHKeySecret("monitor")
	assert.True(t, ok)
	assert.Equal(t, "monitor-ssh", secret)
	_, ok = o.SSHKeySecret("monitor-ssh")
	assert.False(t, ok, "a key is found by its name, not its secret's")
	assert.True(t, o.BoundToSSH("services-ssh"))
	assert.True(t, o.BoundToSSH("monitor-ssh"))
	assert.False(t, o.BoundToSSH("web1-key"))
	assert.False(t, o.BoundToSSH(""))
	assert.False(t, o.BoundToSSH("services"), "a key's name is not a secret")
}

func TestTwoTagsWithTwoKeysForOneHostLeaveItWithNone(t *testing.T) {
	// A configuration that loads never has this; SSHHosts still picks no key.
	o := Orchestrator{Tags: map[string]Bundle{
		"a": {SSH: []SSHHost{{Host: "web1.example", Key: "one"}}},
		"b": {SSH: []SSHHost{{Host: "web1.example:22", Key: "two"}, {Host: "web2.example", Key: "two"}}},
	}}
	assert.Equal(t, map[string]string{"web2.example:22": "two"}, o.SSHHosts([]string{"a", "b"}))
}

func TestTheOldSingleSSHKeyIsRefused(t *testing.T) {
	for name, body := range map[string]string{
		"alone":           "secrets: [{name: k, file: /dev/null}]\nssh: {key: k}\n",
		"beside the keys": "secrets: [{name: k, file: /dev/null}]\nssh: {key: k, keys: {lab: {secret: k}}}\n",
		"empty":           "ssh: {key: ''}\n",
		"null":            "ssh: {key: null}\n",
		"no value":        "ssh:\n  key:\n",
	} {
		_, err := loadNode(t, body)
		require.ErrorIs(t, err, ErrLegacySSHKey, name)
		assert.ErrorContains(t, err, "ssh: key: the single node key was removed (ADR-0163)", name)
		assert.ErrorContains(t, err, "ssh.keys.<name>: {secret: <secret>}", name)
	}
}

func TestATagSSHHostWithoutAKeyIsRefused(t *testing.T) {
	for name, tags := range map[string]string{
		"the old bare form": "tags: {lab: {ssh: [192.168.1.9]}}\n",
		"no key named":      "tags: {lab: {ssh: [{host: 192.168.1.9}]}}\n",
	} {
		_, err := loadNode(t, sshConf+tags)
		require.Error(t, err, name)
		assert.ErrorContains(t, err, `tags.lab.ssh[0]: ssh host "192.168.1.9" names no key`, name)
		assert.ErrorContains(t, err, "{host: 192.168.1.9, key: <name>}", name)
	}
}

func TestSSHKeyConflictsAreConfigErrors(t *testing.T) {
	for name, tc := range map[string]struct{ body, want string }{
		"two tags, two keys, one host": {sshConf + "tags:\n  a: {ssh: [{host: 192.168.1.9, key: services}]}\n  b: {ssh: [{host: \"192.168.1.9:22\", key: monitor}]}\n",
			`tags.b.ssh[0]: ssh host 192.168.1.9:22 names key "monitor", but tags.a names key "services" for it`},
		"one tag, two keys, one host": {sshConf + "tags:\n  a: {ssh: [{host: nas.example, key: services}, {host: nas.example, key: monitor}]}\n",
			`tags.a.ssh[1]: ssh host nas.example:22 names key "monitor", but tags.a names key "services" for it`},
		"an unknown key": {sshConf + "tags:\n  a: {ssh: [{host: nas.example, key: backup}]}\n",
			`tags.a.ssh[0]: ssh host "nas.example" names key "backup", which the node does not define under ssh.keys`},
		"a key with no ssh block": {"tags:\n  a: {ssh: [{host: nas.example, key: services}]}\n",
			`names key "services", which the node does not define`},
		"a key bound to an exec host": {"secrets: [{name: k, file: /dev/null}]\nhosts: {u@h: {key: k, known_hosts: \"h ssh-ed25519 A\"}}\nssh: {keys: {lab: {secret: k}}}\n",
			`ssh: keys.lab: secret "k" is already another credential`},
		"a key injected": {"secrets: [{name: k, file: /dev/null, inject: {hosts: [api.example], env: T}}]\nssh: {keys: {lab: {secret: k}}}\n",
			`ssh: keys.lab: secret "k" is injected`},
		"a key with an unknown secret": {"ssh: {keys: {lab: {secret: nope}}}\n",
			`ssh: keys.lab: no secret named "nope" is configured`},
		"a key naming no secret": {"ssh: {keys: {lab: {}}}\n",
			`ssh: keys.lab: no secret is named`},
		"a bad key name": {"secrets: [{name: k, file: /dev/null}]\nssh: {keys: {Lab: {secret: k}}}\n",
			`ssh: keys.Lab: a key name must start with`},
		"bad ssh host": {sshConf + "tags: {lab: {ssh: [{host: Lab.example, key: services}]}}\n",
			`tags.lab.ssh[0]: ssh host "Lab.example"`},
		"one IPv6 host spelled two ways": {sshConf + "tags:\n  a: {ssh: [{host: \"2001:db8::1\", key: services}]}\n  b: {ssh: [{host: \"[2001:0db8::1]:22\", key: monitor}]}\n",
			`tags.b.ssh[0]: ssh host [2001:db8::1]:22 names key "monitor", but tags.a names key "services" for it`},
		"an unknown ssh host field": {sshConf + "tags: {lab: {ssh: [{host: nas.example, key: monitor, typo: bad}]}}\n",
			`field typo not found in an ssh host`},
		"a key name starting with '_'": {"secrets: [{name: k, file: /dev/null}]\nssh: {keys: {_lab: {secret: k}}}\n",
			`ssh: keys._lab: a key name must start with a lowercase letter or digit`},
		"ssh host as user": {sshConf + "tags: {lab: {ssh: [{host: root@192.168.1.9, key: services}]}}\n",
			`tags.lab.ssh[0]: ssh host "root@192.168.1.9"`},
	} {
		_, err := loadNode(t, tc.body)
		require.Error(t, err, name)
		assert.ErrorContains(t, err, tc.want, name)
	}
}
