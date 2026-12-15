package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const sshConf = `secrets:
  - {name: web1-key, file: /dev/null}
  - {name: agent-ssh, file: /dev/null}
hosts:
  deploy@web1: {key: web1-key, known_hosts: "web1 ssh-ed25519 AAAA"}
ssh:
  key: agent-ssh
  known_hosts: "192.168.1.9 ssh-ed25519 CCCC"
`

func TestATagNamesTheSSHHostsAConfinedAgentReaches(t *testing.T) {
	cfg, err := loadNode(t, sshConf+`tags:
  lab:
    ssh: [192.168.1.9, "web3.example:2222"]
  more:
    ssh: ["192.168.1.9:22", nas.example]
`)
	require.NoError(t, err)
	o := cfg.Orchestrator
	assert.Equal(t, []string{"192.168.1.9:22", "nas.example:22", "web3.example:2222"}, o.SSHHosts([]string{"lab", "more", "none"}), "address:port, each once")
	assert.Empty(t, o.SSHHosts(nil))
	assert.Equal(t, "192.168.1.9 ssh-ed25519 CCCC\nweb1 ssh-ed25519 AAAA", o.SSHKnownHosts(), "its own and every exec host's")
	assert.True(t, o.BoundToSSH("agent-ssh"))
	assert.False(t, o.BoundToSSH("web1-key"))
	assert.False(t, o.BoundToSSH(""))
}

func TestTheNodesSSHKeyIsItsOwnCredential(t *testing.T) {
	for name, body := range map[string]string{
		"no key named":     "secrets: [{name: k, file: /dev/null}]\nssh: {known_hosts: x}\n",
		"unknown secret":   "ssh: {key: nope}\n",
		"a host's key":     "secrets: [{name: k, file: /dev/null}]\nhosts: {u@h: {key: k, known_hosts: \"h ssh-ed25519 A\"}}\nssh: {key: k}\n",
		"injected":         "secrets: [{name: k, file: /dev/null, inject: {hosts: [api.example], env: T}}]\nssh: {key: k}\n",
		"tag with no key":  "tags: {lab: {ssh: [192.168.1.9]}}\n",
		"bad ssh host":     "secrets: [{name: k, file: /dev/null}]\nssh: {key: k}\ntags: {lab: {ssh: [\"Lab.example\"]}}\n",
		"ssh host as user": "secrets: [{name: k, file: /dev/null}]\nssh: {key: k}\ntags: {lab: {ssh: [\"root@192.168.1.9\"]}}\n",
	} {
		_, err := loadNode(t, body)
		assert.Error(t, err, name)
	}
}
