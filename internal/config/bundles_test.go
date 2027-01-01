package config

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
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
	m := access.Matrix{Policy: access.TagPolicy{Person: func(string) (bool, []string) { return false, []string{"lights"} }}}
	for _, name := range []string{"TurnOn", "TurnOff", "Status"} {
		assert.Equal(t, name == "TurnOn", m.Allow(access.Person("p"), access.CallTool, access.ToolResource("ha__"+name, tools[name].Tags)), name)
	}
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
		"unknown tool":     {"tags:\n  ha:\n    tools: [ha__Nope]\n", `tool "ha__Nope" is no tool this node offers`},
		"hook level":       {"tags: {watch: {hooks: {logs: {level: debug, scope: user}}}}\n", "hooks.logs"},
		"hook scope":       {"tags: {watch: {hooks: {logs: {level: warn, scope: all}}}}\n", "hooks.logs"},
		"twice":            {"tags:\n  ha:\n    tools: [ha__TurnOn, ha__TurnOn]\n", "listed twice"},
		"bad name":         {"tags:\n  Ha:\n    tools: [ha__TurnOn]\n", "lowercase"},
		"old rules":        {"tags:\n  ha:\n    tools: [ha__TurnOff]\n    policy:\n      - {tool: ha__TurnOff, effect: deny}\n", "ADR-0114"},
		"group off-tag":    {"tags:\n  ha:\n    tools: [ha__TurnOn]\n    groups:\n      off: {level: yellow, tools: [ha__TurnOff]}\n", "not one of the tag's tools"},
		"match off-tag":    {"tags:\n  ha:\n    tools: [ha__TurnOn]\n    groups:\n      off: {level: yellow, matches: [{tool: ha__TurnOff, match: x}]}\n", "not one of the tag's tools"},
		"bad match":        {"tags:\n  ha:\n    tools: [ha__TurnOff]\n    groups:\n      off: {level: yellow, matches: [{tool: ha__TurnOff, match: \"(\"}]}\n", "groups.off: matches[0]"},
		"red, undescribed": {"tags:\n  ha:\n    tools: [ha__TurnOff]\n    groups:\n      off: {level: red, tools: [ha__TurnOff]}\n", "a red group needs a description"},
		"bad group name":   {"tags:\n  ha:\n    tools: [ha__TurnOff]\n    groups:\n      Off: {level: yellow, tools: [ha__TurnOff]}\n", "lowercase"},
		"no level":         {"tags:\n  ha:\n    tools: [ha__TurnOff]\n    groups:\n      off: {tools: [ha__TurnOff]}\n", "level is required"},
		"per-tool tags":    {"mcp_upstreams:\n  - name: ha\n    url: https://ha.example/mcp\n    tools:\n      TurnOn: {tags: [ha]}\n", "ADR-0065"},
		"unknown key":      {"tags:\n  ha:\n    tools: [ha__TurnOn]\n    allow: [x]\n", "allow"},
		"unknown mode":     {"tags:\n  fast:\n    mode: yolo\n", `mode "yolo" is not one of`},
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

func TestATagsGroupsReachTheGateAfterTheNodesOnTheToolAsTheGateNamesIt(t *testing.T) {
	path, err := channelsConfig(t, upstreamsConf+`gate:
  groups:
    power: {level: red, description: node power, commands: [reboot]}
tags:
  ha:
    tools: [ha__TurnOn, ha__TurnOff]
    groups:
      power: {level: yellow, tools: [ha__TurnOn]}
      fridge:
        level: red
        description: Turns the fridge off; the food in it spoils.
        matches: [{tool: ha__TurnOff, match: fridge}]
`)
	require.NoError(t, err)
	cfg, err := Load(path)
	require.NoError(t, err)
	groups := cfg.Orchestrator.DangerGroups(func(t string) string { return "pao." + t })
	by := map[string]gate.Group{}
	for _, g := range groups {
		by[g.Name] = g
	}
	assert.Equal(t, gate.Red, by["power"].Level, "a tag's group of the same name leaves the node's alone")
	assert.Equal(t, []string{"reboot"}, by["power"].Commands)
	assert.Equal(t, []string{"pao.ha__TurnOn"}, by["ha/power"].Tools, "the tag's own group, on the tool as the gate names it")
	fridge := by["ha/fridge"]
	assert.Equal(t, gate.Red, fridge.Level)
	assert.Equal(t, "Turns the fridge off; the food in it spoils.", fridge.Description)
	require.Len(t, fridge.Matches, 1)
	assert.Equal(t, "pao.ha__TurnOff", fridge.Matches[0].Tool)
	assert.Equal(t, "fridge", fridge.Matches[0].Input)
	assert.Equal(t, "ha/fridge", groups[len(groups)-2].Name, "a tag's groups come after the node's, so they only add")
}

const grantConf = "secrets:\n  - {name: k, file: /dev/null}\nhosts:\n  deploy@web1: {key: k, known_hosts: \"web1 ssh-ed25519 AAAA\"}\ntags:\n  %s:\n    exec: {hosts: [deploy@web1], allow: [{binary: uptime}]}\n"

func TestATagWithAnExecBlockCarriesTheExecToolAndAnotherMayListIt(t *testing.T) {
	cfg, err := loadNode(t, fmt.Sprintf(grantConf, "web1-pkg")+"  ops:\n    tools: [exec]\n")
	require.NoError(t, err)
	assert.Equal(t, []string{"ops"}, cfg.Orchestrator.BundlesOf("exec"))
	assert.Equal(t, []string{"ops", "web1-pkg"}, cfg.Orchestrator.ExecToolTags())

}

func TestOnlyTheTagsRegistryDefinesATag(t *testing.T) {
	o := Orchestrator{Tags: map[string]Bundle{"reports": {}}}
	_, ok := o.UndefinedTag([]string{"reports"})
	assert.False(t, ok)
	tag, ok := o.UndefinedTag([]string{"reports", "reprots"})
	assert.True(t, ok)
	assert.Equal(t, "reprots", tag)
}

func TestLogHookWindow(t *testing.T) {
	_, err := channelsConfig(t, "logs: {hook_window: 1ns, keep: -1}\n")
	require.ErrorContains(t, err, "hook_window")
	require.ErrorContains(t, err, "logs.keep")
	var after Config
	after.Orchestrator.Logs.HookWindow = time.Second
	tier, _ := ChangeTier(&Config{}, &after)
	require.Equal(t, NodeRoot, tier)
}

func TestLogHookSettings(t *testing.T) {
	path, err := channelsConfig(t, "logs: {hook_window: 3s}\ntags:\n  watch:\n    hooks:\n      logs: {level: warn, scope: user}\n")
	require.NoError(t, err)
	c, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, "3s", c.Orchestrator.Logs.HookWindow.String())
	b := c.Orchestrator.Tags["watch"]
	assert.Equal(t, &LogHook{Level: "warn", Scope: "user"}, b.Hooks.Logs)
	assert.False(t, b.IsAdminOnly())
}
