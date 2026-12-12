package config

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
)

const upstreamsConf = "mcp_upstreams:\n  - name: ha\n    url: https://ha.example/mcp\n    tools:\n      TurnOn: {risk: read}\n      TurnOff: {}\n      Status: {}\n"

func TestAToolsTagsAreTheBundlesThatListIt(t *testing.T) {
	path, err := channelsConfig(t, upstreamsConf+"tags:\n  ha:\n    tools: [ha__TurnOn, ha__TurnOff]\n  lights:\n    tools: [ha__TurnOn]\n  alice: {}\n")
	require.NoError(t, err)
	cfg, err := Load(path)
	require.NoError(t, err)
	tools := cfg.Orchestrator.MCPUpstreams[0].Tools
	assert.Equal(t, []string{"ha", "lights"}, tools["TurnOn"].Tags, "every bundle listing it, sorted")
	assert.Equal(t, []string{"ha"}, tools["TurnOff"].Tags)
	assert.Empty(t, tools["Status"].Tags, "a tool no bundle lists has no tag")
	assert.Equal(t, gate.RiskRead, tools["TurnOn"].Risk, "its risk stays the tool's")
	assert.Empty(t, cfg.Orchestrator.BundlesOf("ha__Status"))
	assert.Contains(t, cfg.Orchestrator.Tags, "alice", "an empty bundle is a valid tag")
}

func TestATagsBundleMayMarkItATaskAdminTag(t *testing.T) {
	path, err := channelsConfig(t, upstreamsConf+"tags:\n  taskmaster:\n    task_admin: true\n  ha:\n    tools: [ha__TurnOn]\n")
	require.NoError(t, err)
	cfg, err := Load(path)
	require.NoError(t, err)
	assert.True(t, cfg.Orchestrator.TaskAdmin("taskmaster"))
	assert.False(t, cfg.Orchestrator.TaskAdmin("ha"), "a bundle without the mark")
	assert.False(t, cfg.Orchestrator.TaskAdmin("alice"), "a tag nothing defines")
}

func TestTheTagRegistryRejects(t *testing.T) {
	for name, c := range map[string]struct{ body, want string }{
		"unknown tool":    {"tags:\n  ha:\n    tools: [ha__Nope]\n", `tool "ha__Nope" is no tool this node offers`},
		"twice":           {"tags:\n  ha:\n    tools: [ha__TurnOn, ha__TurnOn]\n", "listed twice"},
		"bad name":        {"tags:\n  Ha:\n    tools: [ha__TurnOn]\n", "lowercase"},
		"an allow":        {"tags:\n  ha:\n    tools: [ha__TurnOff]\n    policy:\n      - {tool: ha__TurnOff, effect: allow}\n", "effect must be deny or ask"},
		"no effect":       {"tags:\n  ha:\n    tools: [ha__TurnOff]\n    policy:\n      - {tool: ha__TurnOff}\n", "effect must be deny or ask"},
		"rule off-bundle": {"tags:\n  ha:\n    tools: [ha__TurnOn]\n    policy:\n      - {tool: ha__TurnOff, effect: deny}\n", "not one of the tag's tools"},
		"bad match":       {"tags:\n  ha:\n    tools: [ha__TurnOff]\n    policy:\n      - {tool: ha__TurnOff, match: \"(\", effect: deny}\n", "policy[0]"},
		"per-tool tags":   {"mcp_upstreams:\n  - name: ha\n    url: https://ha.example/mcp\n    tools:\n      TurnOn: {tags: [ha]}\n", "pao config migrate"},
		"unknown key":     {"tags:\n  ha:\n    tools: [ha__TurnOn]\n    allow: [x]\n", "allow"},
		"unknown mode":    {"tags:\n  fast:\n    mode: yolo\n", `mode "yolo" is not one of`},
	} {
		body := c.body
		if name != "per-tool tags" {
			body = upstreamsConf + body
		}
		_, err := channelsConfig(t, body)
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), c.want, name)
	}
}

func TestATagMayNotReuseAnAgentsName(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pao.yaml")
	writeRaw(t, path, "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n"+upstreamsConf+"tags:\n  notes:\n    tools: [ha__TurnOn]\n")
	writeRaw(t, filepath.Join(dir, "profiles", "cc.yaml"), "backend: claude-code\nstartup:\n  command: run\n  ready_pattern: R\n  ready_timeout: 5s\ntranscript:\n  format: claude-code\n")
	writeRaw(t, filepath.Join(dir, "agents", "notes.yaml"), "name: notes\nprofile: cc\ntranscript:\n  path: /t\n")
	_, err := Load(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "tags.notes")
	assert.Contains(t, err.Error(), "may not reuse an agent's name")
}

func TestATagsRulesReachTheGateOnTheToolAsTheGateNamesIt(t *testing.T) {
	path, err := channelsConfig(t, upstreamsConf+"tags:\n  ha:\n    tools: [ha__TurnOn, ha__TurnOff]\n    policy:\n      - {tool: ha__TurnOff, match: fridge, effect: deny}\n      - {tool: ha__TurnOn, effect: ask}\n")
	require.NoError(t, err)
	cfg, err := Load(path)
	require.NoError(t, err)
	rules := cfg.Orchestrator.BundleRules(func(t string) string { return "pao." + t })
	assert.Equal(t, []gate.Rule{
		{Tool: "pao.ha__TurnOff", Match: "fridge", Effect: gate.EffectDeny},
		{Tool: "pao.ha__TurnOn", Effect: gate.EffectAsk},
	}, rules)

	p, err := gate.LoadPolicy(filepath.Join(t.TempDir(), "policy.json"), rules...)
	require.NoError(t, err)
	_, denied := p.Denies("pao.ha__TurnOff", `{"name":"fridge plug"}`)
	assert.True(t, denied, "the deny binds the tool")
	_, denied = p.Denies("pao.ha__TurnOff", `{"name":"lamp"}`)
	assert.False(t, denied, "only where it matches")
	_, asked := p.Asks("pao.ha__TurnOn", `{}`)
	assert.True(t, asked)
}

const legacyToolTags = `node: n1
profiles_dir: profiles
state_dir: state
token_env: PAO_TOKEN
mcp_upstreams:
  - name: ha
    url: https://ha.example/mcp
    tools:
      # turns things on
      TurnOn:
        tags: [ha, lights]
        risk: read
      TurnOff:
        tags: [ha]
      Status: {}
`

func TestSplittingToolTagsMakesTheBundlesAndKeepsTheRest(t *testing.T) {
	out, changed, err := SplitToolTags([]byte(legacyToolTags))
	require.NoError(t, err)
	require.True(t, changed)
	assert.Contains(t, string(out), "# turns things on\n      TurnOn:\n        risk: read\n", "the tool keeps its risk and comment")
	assert.Contains(t, string(out), "      TurnOff: {}\n", "a tool left with nothing is an empty mapping")
	assert.Contains(t, string(out), "tags:\n  ha:\n    tools: [ha__TurnOn, ha__TurnOff]\n  lights:\n    tools: [ha__TurnOn]\n")

	again, changed, err := SplitToolTags(out)
	require.NoError(t, err)
	assert.False(t, changed)
	assert.Equal(t, out, again)

	_, _, err = SplitToolTags([]byte(legacyToolTags + "tags:\n  ha:\n    tools: []\n"))
	assert.ErrorContains(t, err, "tags.ha is already defined")
}

func TestMigrateMovesTheToolTagsAndTheConfigThenLoads(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pao.yaml")
	writeRaw(t, path, legacyToolTags)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "profiles"), 0o755))
	_, err := Load(path)
	require.ErrorIs(t, err, ErrLegacyToolTags)

	done, err := Migrate(path)
	require.NoError(t, err)
	require.Len(t, done, 1)
	assert.Equal(t, path, done[0].Config)
	kept, err := os.ReadFile(path + ".pre-0065")
	require.NoError(t, err)
	assert.Equal(t, legacyToolTags, string(kept))

	cfg, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, []string{"ha", "lights"}, cfg.Orchestrator.MCPUpstreams[0].Tools["TurnOn"].Tags, "the same tags as before")
	assert.Equal(t, []string{"ha"}, cfg.Orchestrator.MCPUpstreams[0].Tools["TurnOff"].Tags)

	again, err := Migrate(path)
	require.NoError(t, err)
	assert.Empty(t, again)
}

const grantConf = "secrets:\n  - {name: k, file: /dev/null}\nhosts:\n  deploy@web1: {key: k, known_hosts: \"web1 ssh-ed25519 AAAA\"}\ntags:\n  %s:\n    exec: {hosts: [deploy@web1], allow: [{binary: uptime}]}\n"

func TestATagWithAnExecBlockCarriesTheExecToolAndAnotherMayListIt(t *testing.T) {
	cfg, err := loadNode(t, fmt.Sprintf(grantConf, "web1-pkg")+"  ops:\n    tools: [exec]\n")
	require.NoError(t, err)
	assert.Equal(t, []string{"ops"}, cfg.Orchestrator.BundlesOf("exec"))
	assert.Equal(t, []string{"ops", "web1-pkg"}, cfg.Orchestrator.ExecToolTags())

	_, err = loadNode(t, fmt.Sprintf(grantConf, "a"))
	assert.ErrorContains(t, err, "tags.a", "a tag may not reuse agent a's name")
}

func TestMigrateDoesNotOverwriteAnEarlierKeptConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pao.yaml")
	writeRaw(t, path, legacyToolTags)
	writeRaw(t, path+".pre-0065", "earlier")
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "profiles"), 0o755))
	_, err := Migrate(path)
	assert.ErrorContains(t, err, "already exists")
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, legacyToolTags, string(b), "nothing changed")
	b, err = os.ReadFile(path + ".pre-0065")
	require.NoError(t, err)
	assert.Equal(t, "earlier", string(b))
}
