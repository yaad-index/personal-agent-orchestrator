package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const bindingConfig = `secrets:
  - {name: key, file: secret.txt}
  - {name: task, env: TASK_TOKEN}
`
const bindingMarks = `mcp_bindable:
  secrets: [key]
  credential_env: [MCP_TOKEN]
`

func TestMCPBindingMarks(t *testing.T) {
	unmarked, err := credConfig(t, bindingConfig)
	require.NoError(t, err)
	marked, err := credConfig(t, bindingConfig+bindingMarks)
	require.NoError(t, err)
	o := marked.Orchestrator
	assert.True(t, unmarked.Orchestrator.ForAgents("key"), "an untagged secret can normally be named by a task")
	assert.False(t, o.ForAgents("key"), "reserve it even before the first binding")
	assert.True(t, o.ForAgents("task"))
	assert.Contains(t, Diff(marked, unmarked).RestartOnly, "mcp_bindable")
	for _, u := range []MCPUpstream{
		{Name: "notes", URL: "https://notes.example", Secret: "key"},
		{Name: "notes", URL: "https://notes.example", CredentialEnv: "MCP_TOKEN"},
	} {
		require.ErrorContains(t, unmarked.Orchestrator.CheckMCPBinding(u), "not marked")
		require.NoError(t, o.CheckMCPBinding(u))
		current := o
		current.MCPUpstreams = []MCPUpstream{u}
		require.NoError(t, current.CheckMCPBinding(u), "the same server may retain its binding")
		u.Name = "other"
		require.ErrorContains(t, current.CheckMCPBinding(u), "already belongs")
	}
	require.ErrorContains(t, o.CheckMCPBinding(MCPUpstream{Name: "notes", URL: "https://notes.example", Secret: "task"}), "not marked")
}

func TestMCPBindingRefusesIneligibleSecrets(t *testing.T) {
	u := MCPUpstream{Name: "notes", URL: "https://notes.example", Secret: "key"}
	for _, tc := range []struct {
		name   string
		change func(*Orchestrator)
		want   string
	}{
		{"missing", func(o *Orchestrator) { o.Secrets = nil }, "no secret"},
		{"tag", func(o *Orchestrator) { o.Secrets[0].Tags = []string{"team"} }, "tags or injection"},
		{"injected", func(o *Orchestrator) { o.Secrets[0].Inject = &SecretInject{} }, "tags or injection"},
		{"task alias", func(o *Orchestrator) { o.Secrets[0].Env = "TASK_TOKEN" }, "also holds secret"},
		{"command", func(o *Orchestrator) {
			o.MCPUpstreams = []MCPUpstream{{Name: "local", Command: []string{"serve"}, Secret: "key"}}
		}, "already belongs"},
		{"oauth", func(o *Orchestrator) {
			o.MCPUpstreams = []MCPUpstream{{Name: "other", OAuth: &UpstreamOAuth{ClientSecret: "key"}}}
		}, "already belongs"},
		{"other server environment", func(o *Orchestrator) { o.MCPUpstreams = []MCPUpstream{{Name: "other", CredentialEnv: "KEY"}} }, "shares the credential"},
		{"provider", func(o *Orchestrator) { o.Providers = []Provider{{CredentialSecret: "key"}} }, "another service"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := Orchestrator{Secrets: []Secret{{Name: "key", Env: "KEY"}, {Name: "task", Env: "TASK_TOKEN"}}, MCPBindable: MCPBindable{Secrets: []string{"key"}}}
			tc.change(&o)
			require.ErrorContains(t, o.CheckMCPBinding(u), tc.want)
		})
	}
}

func TestMCPMarksCheckedAtLoad(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{"mcp_bindable: {secrets: [missing]}", "no secret"},
		{"mcp_bindable: {credential_env: [bad-name]}", "environment variable names"},
		{"mcp_bindable: {credential_env: [TASK_TOKEN]}", "also holds secret"},
		{"mcp_bindable: {credential_env: [PAO_TOKEN]}", "node token"},
		{"mcp_bindable: {secrets: [key]}", "also holds secret"},
	} {
		_, err := credConfig(t, bindingConfig+"  - {name: copy, file: ./secret.txt}\n"+tc.body+"\n")
		require.ErrorContains(t, err, tc.want)
	}
	_, err := credConfig(t, bindingMarks+"secrets: [{name: key, env: KEY, tags: [team]}]\n")
	require.ErrorContains(t, err, "tags or injection")
}

func TestMCPMarksStayWithOperator(t *testing.T) {
	_, err := withKey([]byte(paoHead), "mcp_bindable", nil)
	require.ErrorContains(t, err, "operator")
	pao, _ := folderNode(t, nil)
	write(t, pao, paoHead+providerPool+bindingConfig+bindingMarks)
	store := NewStore(pao, Loader{}, NewLive(mustLoad(t, pao)))
	before := read(t, pao)
	for _, def := range []any{nil, map[string]any{"name": "key", "env": "OTHER"}} {
		_, err := store.Propose(SecretChange("key", def))
		require.ErrorContains(t, err, "only the operator")
	}
	_, err = store.Propose(SecretChange("task", map[string]any{"name": "task", "env": "TASK_TOKEN", "bindable": true}))
	require.ErrorContains(t, err, "field bindable not found")
	assert.Equal(t, before, read(t, pao))
	write(t, pao, paoHead+providerPool+bindingConfig)
	assert.True(t, mustLoad(t, pao).Orchestrator.ForAgents("key"))
}

func TestOperatorUpstreamsNeedNoMarks(t *testing.T) {
	const upstream = `mcp_upstreams:
  - {name: notes, url: "https://notes.example", secret: key, tools: {read: {}}}
  - {name: files, url: "https://files.example", credential_env: FILES_TOKEN, tools: {read: {}}}
`
	cfg, err := credConfig(t, bindingConfig+upstream)
	require.NoError(t, err)
	assert.False(t, cfg.Orchestrator.ForAgents("key"))
	require.ErrorContains(t, cfg.Orchestrator.CheckMCPBinding(cfg.Orchestrator.MCPUpstreams[0]), "not marked")
	cfg, err = credConfig(t, bindingConfig+upstream+bindingMarks)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"FILES_TOKEN", "MCP_TOKEN"}, cfg.Orchestrator.MCPCredentialEnvs())
}

func TestMCPBindingOnlyOnOrdinaryURLs(t *testing.T) {
	cfg, err := credConfig(t, bindingConfig+bindingMarks)
	require.NoError(t, err)
	o := cfg.Orchestrator
	const endpoint = "https://notes.example"
	require.NoError(t, o.CheckMCPBinding(MCPUpstream{Name: "notes", URL: endpoint}), "an uncredentialed URL needs no mark")
	for _, u := range []MCPUpstream{
		{Command: []string{"serve"}, Secret: "key", SecretEnv: "KEY"},
		{URL: endpoint, OAuth: &UpstreamOAuth{}},
		{URL: endpoint, PerAgent: true, Secret: "key"},
		{URL: endpoint, View: true, Secret: "key"},
		{URL: endpoint, Forms: &UpstreamForms{}, Secret: "key"},
	} {
		require.ErrorContains(t, o.CheckMCPBinding(u), "ordinary URL")
	}
	require.ErrorContains(t, o.CheckMCPBinding(MCPUpstream{URL: endpoint, Secret: "key", CredentialEnv: "MCP_TOKEN"}), "not both")
	o.MCPBindable.CredentialEnv = []string{"TASK_TOKEN"}
	require.ErrorContains(t, o.CheckMCPBinding(MCPUpstream{URL: endpoint, CredentialEnv: "TASK_TOKEN"}), "also holds secret")
}
