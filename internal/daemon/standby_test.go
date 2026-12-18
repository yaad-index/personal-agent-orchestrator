package daemon

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// TestAStandingAgentIsTrustedForTheSecretsItsTagsGrant pins ADR-0109 at
// launch: a confined standing agent is trusted for the hosts of each
// injectable secret one of its tags, or none, grants, never for a file-held
// secret's nor for a host it passes untouched.
func TestAStandingAgentIsTrustedForTheSecretsItsTagsGrant(t *testing.T) {
	o := config.Orchestrator{Secrets: []config.Secret{
		{Name: "gh", Tags: []string{"review"}, Inject: &config.SecretInject{Hosts: []string{"api.github.test"}, Env: "GH"}},
		{Name: "open", Inject: &config.SecretInject{Hosts: []string{"open.test"}, Env: "OPEN"}},
		{Name: "other", Tags: []string{"books"}, Inject: &config.SecretInject{Hosts: []string{"books.test"}, Env: "B"}},
		{Name: "file", Tags: []string{"review"}, File: "/k"},
	}}
	assert.Equal(t, []string{"api.github.test", "open.test"}, standbyHosts(o, []string{"review"}))
	assert.Equal(t, []string{"open.test"}, standbyHosts(o, []string{"lights"}), "an untagged secret is any agent's")

	e := &egressPlane{standby: func(p core.Profile) []string { return standbyHosts(o, p.Tags) }}
	assert.Equal(t, []string{"open.test"}, e.standbyFor(core.Profile{Tags: []string{"review"}}, []string{"api.github.test"}), "a pass host is never standby")
}

func TestOnlyAnInjectedSecretOnAConfinedAgentIsReady(t *testing.T) {
	o := config.Orchestrator{Secrets: []config.Secret{
		{Name: "gh", Inject: &config.SecretInject{Hosts: []string{"api.github.test"}, Env: "GH"}},
		{Name: "file", File: "/k"},
	}}
	e := &egressPlane{confined: map[string]bool{}}
	r := runningSecrets{e: e, orch: o}
	assert.False(t, r.Ready("bee", "file"), "a file-held secret goes only to a one-off")
	assert.False(t, r.Ready("bee", "gh"), "an agent not confined has no proxy to put it in")
	_, _, err := r.Attach("bee", "file")
	assert.Error(t, err)
}
