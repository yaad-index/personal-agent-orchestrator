package mcpsrv

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/nodeadmin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/testdir"
	"github.com/yaad-index/personal-agent-orchestrator/internal/update"
)

const nodeProfile = `backend: claude-code
startup:
  command: run-agent
  ready_pattern: READY
  ready_timeout: 30s
transcript:
  path: "{workdir}/log"
  format: claude-code
workdir:
  files:
    notes: hello
`

func nodeToolServer(t *testing.T) (string, string, *config.Live, *lockedGate) {
	t.Helper()
	dir := testdir.OutsideGit(t)
	src := filepath.Join(dir, "skills")
	require.NoError(t, os.Mkdir(src, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(src, "review.md"), []byte("Review"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(src, "index.yaml"), []byte("skills: [{name: review, file: review.md, description: Review}]\n"), 0600))
	path := filepath.Join(dir, "pao.yaml")
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "people", "op"), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "people", "op", "index.yaml"), []byte("operator: true\n"), 0600))
	require.NoError(t, os.WriteFile(path, []byte(`node: n1
profiles_dir: profiles
state_dir: state
token_env: PAO_TOKEN
providers:
  - {name: p1, kind: bot, credential_env: PAO_P1}
  - {name: p2, kind: bot, credential_env: PAO_P2}
tags:
  upkeep: {node: admin}
  keys: {node: root}
`), 0600))
	cfg, err := config.Load(path)
	require.NoError(t, err)
	live := config.NewLive(cfg)
	g := &lockedGate{allow: true}
	svc := &nodeadmin.Service{LogDir: dir, Store: config.NewStore(path, config.Loader{}, live), Gate: g,
		Carries: func(name string) []string { return []string{name} },
		TierOf:  func(tags []string) config.NodeTier { return live.Orchestrator().NodeTierOf(tags) }}
	url := serve(t, sampleOps, staticResolver{"a": access.Agent("upkeep"), "r": access.Agent("keys"), "b": access.Agent("basic"), "o": access.Operator}, WithNodeAdmin(svc, nil))
	return url, dir, live, g
}

func TestNodeTools(t *testing.T) {
	url, dir, live, g := nodeToolServer(t)
	admin, root := connect(t, url, "a"), connect(t, url, "r")
	for _, token := range []string{"b", "o"} {
		names := listed(t, connect(t, url, token))
		for _, tool := range nodeTools {
			assert.NotContains(t, names, tool.name)
		}
	}
	names := listed(t, admin)
	for _, tool := range nodeTools {
		assert.Contains(t, names, tool.name)
	}
	args := func(text string) map[string]any { return map[string]any{"name": "draft", "yaml": text} }
	for _, bad := range []struct{ tool, text string }{
		{"create_tag", "node: root"}, {"create_tag", "mode: ask"}, {"create_tag", "groups: {review: {level: red, commands: [run]}}"},
		{"create_tag", "unknown: bad"}, {"create_tag", "{}\n---\n{}"}, {"edit_tag", "{}"}, {"remove_tag", ""},
		{"edit_profile", nodeProfile}, {"create_profile", "unknown: field"}, {"remove_profile", ""},
	} {
		failed, msg := toolText(t, admin, bad.tool, args(bad.text))
		require.True(t, failed, "%s %s: %s", bad.tool, bad.text, msg)
	}
	assert.Empty(t, g.questions())
	for _, op := range []struct{ tool, text string }{
		{"create_profile", nodeProfile}, {"edit_profile", strings.Replace(nodeProfile, "hello", "changed", 1)}, {"remove_profile", ""},
		{"create_tag", "{}"}, {"edit_tag", "skills: [review]"}, {"remove_tag", ""},
	} {
		out := structured[nodeOutput](t, admin, op.tool, args(op.text))
		require.True(t, out.Applied, op.tool)
		qs := g.questions()
		require.NotEmpty(t, qs)
		assert.Equal(t, "pao.node_admin."+op.tool, qs[len(qs)-1].Tool)
		assert.Equal(t, "upkeep", qs[len(qs)-1].Agent)
	}
	require.Len(t, g.questions(), 6)
	assert.Contains(t, string(g.questions()[1].Input), "hello")
	assert.Contains(t, string(g.questions()[1].Input), "changed")
	assert.NoFileExists(t, filepath.Join(dir, "profiles", "draft.yaml"))
	assert.NotContains(t, live.Orchestrator().Tags, "draft")
	structured[nodeOutput](t, root, "create_tag", args("node: admin"))
	for _, tool := range []string{"edit_tag", "remove_tag"} {
		arg := args("{}")
		if tool == "remove_tag" {
			delete(arg, "yaml")
		}
		failed, msg := toolText(t, admin, tool, arg)
		require.True(t, failed, msg)
		assert.Contains(t, msg, "node-root")
	}
	structured[nodeOutput](t, root, "remove_tag", map[string]any{"name": "draft"})
	qs := g.questions()
	require.Len(t, qs, 8)
	assert.Equal(t, "pao.node_root.create_tag", qs[6].Tool)
	assert.Equal(t, "pao.node_root.remove_tag", qs[7].Tool)
	structured[nodeOutput](t, root, "edit_tag", map[string]any{"name": "upkeep", "yaml": "{}"})
	assert.NotContains(t, listed(t, admin), "create_tag")
}

func TestNodeManagementTools(t *testing.T) {
	url, _, _, g := nodeToolServer(t)
	admin, root := connect(t, url, "a"), connect(t, url, "r")
	change := func(tool, name, body string, protected bool) nodeOutput {
		t.Helper()
		args := map[string]any{"name": name, "yaml": body}
		n := len(g.questions())
		client, action := admin, "pao.node_admin."
		if protected {
			failed, msg := toolText(t, admin, tool, args)
			require.True(t, failed, msg)
			require.Len(t, g.questions(), n)
			client, action = root, "pao.node_root."
		}
		out := structured[nodeOutput](t, client, tool, args)
		require.Len(t, g.questions(), n+1)
		require.Equal(t, action+tool, g.questions()[n].Tool)
		return out
	}
	change("create_person", "member", "{}", false)
	change("edit_person", "member", `handles: {p1: "12"}`, true)
	change("create_channel", "member/inbox", "id: 1\nprovider: p1\ntarget: private", false)
	change("edit_person", "member", "base_channel: inbox", false)
	change("edit_person", "member", `base_channel: ""`, false)
	change("remove_channel", "member/inbox", "", false)
	change("create_channel", "op/main", "id: 2\nprovider: p1\ntarget: private", true)
	change("edit_channel", "op/main", "id: 2\nprovider: p2\ntarget: private", true)
	change("remove_channel", "op/main", "", true)
	out := change("create_account", "pool", "metered: false", false)
	require.Equal(t, config.NoteRestart, out.Note)
	change("edit_account", "pool", "metered: true\nreader: claude-subscription\ncredentials: creds.json", true)
	change("remove_account", "pool", "", true)
	n := len(g.questions())
	for _, op := range []struct{ tool, name, body string }{
		{"edit_person", "member", "attachments: {}"},
		{"set_routes", "op", "defaults: {unknown: missing}"},
		{"create_account", "pool", "unknown: true"},
		{"create_channel", "member/inbox", "id: 3\nprovider: missing\ntarget: private"},
	} {
		failed, msg := toolText(t, admin, op.tool, map[string]any{"name": op.name, "yaml": op.body})
		require.True(t, failed, msg)
	}
	require.Len(t, g.questions(), n)
}

func TestRestartNodeTool(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pao.yaml")
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "people", "op"), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "people", "op", "index.yaml"), []byte("operator: true\n"), 0600))
	require.NoError(t, os.WriteFile(path, []byte("node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\ntags:\n  upkeep: {node: admin}\n"), 0600))
	cfg, err := config.Load(path)
	require.NoError(t, err)
	live := config.NewLive(cfg)
	g := &lockedGate{allow: true}
	var restarts atomic.Int32
	svc := &nodeadmin.Service{Store: config.NewStore(path, config.Loader{}, live), Gate: g,
		Carries:     func(name string) []string { return []string{name} },
		TierOf:      func(tags []string) config.NodeTier { return live.Orchestrator().NodeTierOf(tags) },
		RestartNode: func() { restarts.Add(1) },
		Restarts:    &nodeadmin.RestartGuard{Path: filepath.Join(dir, "state", "agent-restarts.json")}}
	url := serve(t, sampleOps, staticResolver{"a": access.Agent("upkeep"), "b": access.Agent("basic")}, WithNodeAdmin(svc, nil))
	admin := connect(t, url, "a")
	assert.NotContains(t, listed(t, connect(t, url, "b")), ToolRestartNode)
	assert.Contains(t, listed(t, admin), ToolRestartNode)

	failed, msg := toolText(t, admin, ToolRestartNode, map[string]any{"reason": ""})
	require.True(t, failed, msg)
	out := structured[restartOutput](t, admin, ToolRestartNode, map[string]any{"reason": "apply the new account"})
	assert.True(t, out.Restarting)
	assert.Equal(t, int32(1), restarts.Load())
	qs := g.questions()
	require.Len(t, qs, 1)
	assert.Equal(t, "pao.node_admin.restart_node", qs[0].Tool)
	assert.Contains(t, string(qs[0].Input), "apply the new account")

	// Asked again at once: the loop guard refuses it before the gate.
	failed, msg = toolText(t, admin, ToolRestartNode, map[string]any{"reason": "again"})
	require.True(t, failed, msg)
	assert.Contains(t, msg, "restart-loop guard")
	assert.Len(t, g.questions(), 1)
	assert.Equal(t, int32(1), restarts.Load())
}

func TestRestartNodeToolIsNotOfferedWithoutARestart(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pao.yaml")
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "people", "op"), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "people", "op", "index.yaml"), []byte("operator: true\n"), 0600))
	require.NoError(t, os.WriteFile(path, []byte("node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\ntags:\n  upkeep: {node: admin}\n"), 0600))
	cfg, err := config.Load(path)
	require.NoError(t, err)
	live := config.NewLive(cfg)
	svc := &nodeadmin.Service{Store: config.NewStore(path, config.Loader{}, live), Gate: &lockedGate{allow: true},
		Carries: func(name string) []string { return []string{name} },
		TierOf:  func(tags []string) config.NodeTier { return live.Orchestrator().NodeTierOf(tags) }}
	url := serve(t, sampleOps, staticResolver{"a": access.Agent("upkeep")}, WithNodeAdmin(svc, nil))
	names := listed(t, connect(t, url, "a"))
	assert.Contains(t, names, "create_tag")
	assert.NotContains(t, names, ToolRestartNode)
	assert.NotContains(t, names, ToolUpdateNode)
}

func TestUpdateNodeTool(t *testing.T) {
	if update.Check("pao-v1.1.0") != nil {
		t.Skip("platform has no release binary")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "pao.yaml")
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "people", "op"), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "people", "op", "index.yaml"), []byte("operator: true\n"), 0600))
	require.NoError(t, os.WriteFile(path, []byte("node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\ntags:\n  upkeep: {node: admin}\n  keys: {node: root}\n"), 0600))
	cfg, err := config.Load(path)
	require.NoError(t, err)
	live := config.NewLive(cfg)
	g := &lockedGate{allow: true}
	var updates []string
	svc := &nodeadmin.Service{Store: config.NewStore(path, config.Loader{}, live), Gate: g,
		Carries:    func(name string) []string { return []string{name} },
		TierOf:     func(tags []string) config.NodeTier { return live.Orchestrator().NodeTierOf(tags) },
		UpdateNode: func(u nodeadmin.PendingUpdate) error { updates = append(updates, u.Tag); return nil },
		Version:    "pao-v1.0.0",
		Restarts:   &nodeadmin.RestartGuard{Path: filepath.Join(dir, "state", "agent-restarts.json")}}
	url := serve(t, sampleOps, staticResolver{"a": access.Agent("upkeep"), "r": access.Agent("keys"), "b": access.Agent("basic")}, WithNodeAdmin(svc, nil))
	admin := connect(t, url, "a")
	assert.NotContains(t, listed(t, connect(t, url, "b")), ToolUpdateNode, "not offered without a node tag")
	assert.Contains(t, listed(t, admin), ToolUpdateNode)
	assert.Contains(t, listed(t, connect(t, url, "r")), ToolUpdateNode, "node-root inherits it")

	failed, msg := toolText(t, admin, ToolUpdateNode, map[string]any{"version": "1.1.0"})
	require.True(t, failed, msg)
	assert.Empty(t, g.questions())

	out := structured[updateOutput](t, admin, ToolUpdateNode, map[string]any{"version": "pao-v1.1.0"})
	assert.True(t, out.Updating)
	assert.Equal(t, "pao-v1.1.0", out.Version)
	assert.Contains(t, out.Note, "allowed is not done")
	assert.Equal(t, []string{"pao-v1.1.0"}, updates)
	qs := g.questions()
	require.Len(t, qs, 1)
	assert.Equal(t, "pao.node_admin.update_node", qs[0].Tool)
	assert.Contains(t, string(qs[0].Input), `"version":"pao-v1.1.0"`)

	// The same loop guard as a restart: asked again at once, refused before the gate.
	failed, msg = toolText(t, admin, ToolUpdateNode, map[string]any{"version": "pao-v1.2.0"})
	require.True(t, failed, msg)
	assert.Contains(t, msg, "restart-loop guard")
	assert.Len(t, g.questions(), 1)
}

func TestMCPUpstreamToolsAreOfferedOnlyAtNodeRoot(t *testing.T) {
	url, _, _, g := nodeToolServer(t)
	for _, token := range []string{"a", "b", "o"} {
		names := listed(t, connect(t, url, token))
		for _, tool := range mcpUpstreamTools {
			assert.NotContains(t, names, tool.name, token)
		}
	}
	root := connect(t, url, "r")
	names := listed(t, root)
	for _, tool := range mcpUpstreamTools {
		assert.Contains(t, names, tool.name)
	}
	out := structured[nodeOutput](t, root, nodeadmin.KindCreateMCPUpstream, map[string]any{"name": "wiki", "yaml": "url: https://wiki.example/mcp\ntools: {q: {}}\n"})
	assert.Equal(t, config.NoteRestart, out.Note, "the restart is its own act")
	qs := g.questions()
	require.Len(t, qs, 1)
	assert.Equal(t, "pao.node_root.create_mcp_upstream", qs[0].Tool)
	assert.Contains(t, string(qs[0].Input), "https://wiki.example/mcp")
	failed, msg := toolText(t, root, nodeadmin.KindCreateMCPUpstream, map[string]any{"name": "shell", "yaml": "command: [sh]\n"})
	require.True(t, failed)
	assert.Contains(t, msg, "command")
}

func TestReadTag(t *testing.T) {
	url, dir, _, g := nodeToolServer(t)
	admin, root := connect(t, url, "a"), connect(t, url, "r")
	for _, token := range []string{"b", "o"} {
		assert.NotContains(t, listed(t, connect(t, url, token)), "read_tag")
	}
	path := filepath.Join(dir, "pao.yaml")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	t.Setenv("TEST_SECRET_SOURCE", "never-return-this")
	data = append(data, []byte(`  review:
    env: {STYLE: concise}
    skills: [proofread]
    mode: ask
    tools: [exec]
    mounts: [{folder: /work, mode: ro}]
    ssh: [{host: example.invalid, key: lab}]
secrets:
  - {name: key, env: TEST_SECRET_SOURCE, tags: [review]}
  - {name: other, file: private-file, tags: [keys]}
`)...)
	require.NoError(t, os.WriteFile(path, data, 0600))
	names := structured[config.TagRead](t, admin, "read_tag", map[string]any{})
	assert.Equal(t, []string{"keys", "review", "upkeep"}, names.Tags)
	assert.Empty(t, names.YAML)
	args := map[string]any{"name": "review"}
	for _, client := range []*mcp.ClientSession{admin, root} {
		out := structured[config.TagRead](t, client, "read_tag", args)
		assert.Equal(t, "review", out.Name)
		assert.Equal(t, []string{"key"}, out.Secrets)
		var b config.Bundle
		require.NoError(t, yaml.Unmarshal([]byte(out.YAML), &b))
		assert.Equal(t, "concise", b.Env["STYLE"])
		assert.Equal(t, []string{"proofread"}, b.Skills)
		assert.Equal(t, "ask", string(b.Mode))
		assert.Equal(t, []string{"exec"}, b.Tools)
		assert.Equal(t, []config.SSHHost{{Host: "example.invalid", Key: "lab"}}, b.SSH, "each ssh host with its key's name")
		require.Len(t, b.Mounts, 1)
		assert.Equal(t, "/work", b.Mounts[0].Folder)
		failed, text := toolText(t, client, "read_tag", args)
		require.False(t, failed)
		for _, hidden := range []string{"never-return-this", "TEST_SECRET_SOURCE", "private-file", "other"} {
			assert.NotContains(t, text, hidden)
		}
	}
	failed, msg := toolText(t, admin, "read_tag", map[string]any{"name": "missing"})
	require.True(t, failed)
	assert.Contains(t, msg, "unknown tag")
	for _, q := range g.questions() {
		assert.Equal(t, "pao.node_admin.read_tag", q.Tool)
	}
	require.Len(t, g.questions(), 6)
	g.mu.Lock()
	g.allow = false
	g.mu.Unlock()
	failed, msg = toolText(t, admin, "read_tag", args)
	require.True(t, failed)
	assert.NotContains(t, msg, "proofread")
	after, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, data, after)
}

func TestReadTagForEdit(t *testing.T) {
	url, _, live, _ := nodeToolServer(t)
	admin := connect(t, url, "a")
	args := map[string]any{"name": "draft", "yaml": "skills: [review]\nenv: {STYLE: concise}"}
	failed, msg := toolText(t, admin, "create_tag", args)
	require.False(t, failed, msg)
	out := structured[config.TagRead](t, admin, "read_tag", map[string]any{"name": "draft"})
	args["yaml"] = strings.Replace(out.YAML, "concise", "full", 1)
	failed, msg = toolText(t, admin, "edit_tag", args)
	require.False(t, failed, msg)
	b := live.Orchestrator().Tags["draft"]
	assert.Equal(t, "full", b.Env["STYLE"])
	assert.Equal(t, []string{"review"}, b.Skills)
}

func TestReadTagDoesNotEchoInvalidConfiguration(t *testing.T) {
	url, dir, _, _ := nodeToolServer(t)
	admin := connect(t, url, "a")
	path := filepath.Join(dir, "pao.yaml")
	require.NoError(t, os.WriteFile(path, []byte("secrets: private-content\n"), 0600))
	failed, msg := toolText(t, admin, "read_tag", map[string]any{})
	require.True(t, failed)
	assert.Contains(t, msg, "cannot read tag definitions")
	assert.NotContains(t, msg, "private-content")
}

// Every node-admin tool offered as read-only is read as a read at the gate,
// and no change act is: the read rules follow the tools' ReadOnlyHint.
func TestNodeAdminReadOnlyToolsAreReadsAtTheGate(t *testing.T) {
	url, _, _, _ := nodeToolServer(t)
	p, err := gate.LoadPolicy(filepath.Join(t.TempDir(), "policy.json"), GateRules(DefaultServerName)...)
	require.NoError(t, err)
	tools, plain := listed(t, connect(t, url, "a")), listed(t, connect(t, url, "b"))
	require.Contains(t, tools, nodeadmin.KindReadTag)
	checked := 0
	for name, tool := range tools {
		if _, everyone := plain[name]; everyone {
			continue // not a node tool
		}
		checked++
		readOnly := tool.Annotations != nil && tool.Annotations.ReadOnlyHint
		if name == nodeadmin.KindReadLog {
			assert.True(t, readOnly)
			assert.False(t, p.Reads(nodeadmin.Action(config.NodeAdmin, name), `{}`))
			continue
		}
		assert.Equal(t, readOnly, p.Reads(nodeadmin.Action(config.NodeAdmin, name), `{}`), name)
	}
	assert.Greater(t, checked, 1)
}

func TestNodeLog(t *testing.T) {
	url, dir, _, _ := nodeToolServer(t)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "node.log"), []byte("2026-01-01T00:00:00Z INFO start\n2026-01-02T00:00:00Z ERROR update failed\n"), 0600))
	assert.NotContains(t, listed(t, connect(t, url, "b")), "read_node_log")
	for _, key := range []string{"a", "r"} {
		got := structured[struct {
			Lines []string `json:"lines"`
		}](t, connect(t, url, key), "read_node_log", map[string]any{"level": "warn"})
		assert.Equal(t, []string{"2026-01-02T00:00:00Z ERROR update failed"}, got.Lines)
	}
}

func TestOperateNode(t *testing.T) {
	svc := &nodeadmin.Service{Carries: func(string) []string { return []string{"ops"} }, TierOf: func([]string) config.NodeTier { return config.NodeAdmin },
		Operator: func(_ context.Context, who access.Subject, in nodeadmin.OperatorInput) (any, error) {
			return []string{who.Name, in.Operation}, nil
		}}
	u := serve(t, sampleOps, staticResolver{"a": access.Agent("helper")}, WithNodeAdmin(svc, nil))
	out := structured[map[string][]string](t, connect(t, u, "a"), "operate_node", map[string]any{"operation": "node"})
	require.Equal(t, []string{"helper", "node"}, out["result"])
}

func TestGatePolicyToolsAreOfferedOnlyAtNodeRoot(t *testing.T) {
	url, _, live, g := nodeToolServer(t)
	for _, token := range []string{"a", "b", "o"} {
		names := listed(t, connect(t, url, token))
		for _, tool := range rootNodeTools {
			assert.NotContains(t, names, tool.name, token)
		}
	}
	root := connect(t, url, "r")
	names := listed(t, root)
	for _, tool := range rootNodeTools {
		assert.Contains(t, names, tool.name)
	}
	out := structured[nodeOutput](t, root, "set_danger_group", map[string]any{"name": "deploys", "yaml": "level: red\ndescription: Ships a build.\ncommands: [deploy]\n"})
	assert.True(t, out.Applied)
	assert.Equal(t, "red", live.Orchestrator().Gate.Groups["deploys"].Level)
	structured[nodeOutput](t, root, "set_gate_setting", map[string]any{"name": "ask_timeout", "yaml": "5m"})
	assert.Equal(t, "5m0s", live.Orchestrator().Gate.AskTimeout.String())
	structured[nodeOutput](t, root, "set_gate_setting", map[string]any{"name": "ask_timeout"})
	assert.NotEqual(t, "5m0s", live.Orchestrator().Gate.AskTimeout.String(), "no value removes the setting")
	structured[nodeOutput](t, root, "remove_danger_group", map[string]any{"name": "deploys"})
	assert.NotContains(t, live.Orchestrator().Gate.Groups, "deploys")
	qs := g.questions()
	require.Len(t, qs, 4)
	for i, tool := range []string{"set_danger_group", "set_gate_setting", "set_gate_setting", "remove_danger_group"} {
		assert.Equal(t, "pao.node_root."+tool, qs[i].Tool)
	}
	assert.Contains(t, string(qs[0].Input), "Ships a build.", "the gate is shown the group")
}

func TestNodeSettingsAreTieredByWhatTheyHold(t *testing.T) {
	url, dir, _, g := nodeToolServer(t)
	admin, root := connect(t, url, "a"), connect(t, url, "r")
	assert.Contains(t, listed(t, admin), "set_node_setting")
	onDisk := func() config.Orchestrator {
		cfg, err := config.Load(filepath.Join(dir, "pao.yaml"))
		require.NoError(t, err)
		return cfg.Orchestrator
	}

	out := structured[nodeOutput](t, admin, "set_node_setting", map[string]any{"name": "budget", "yaml": "poll: 7m\n"})
	assert.Equal(t, config.NoteRestart, out.Note, "the budget is taken at start")
	assert.Equal(t, "7m0s", onDisk().Budget.Poll.String())
	qs := g.questions()
	require.Len(t, qs, 1)
	assert.Equal(t, "pao.node_admin.set_node_setting", qs[0].Tool)

	failed, msg := toolText(t, admin, "set_node_setting", map[string]any{"name": "unattended_tags", "yaml": "[upkeep]"})
	require.True(t, failed)
	assert.Contains(t, msg, "node-root")
	assert.Contains(t, msg, "without the gate asking")
	for _, key := range []string{"hosts", "listen"} {
		failed, msg = toolText(t, root, "set_node_setting", map[string]any{"name": key, "yaml": "{}"})
		require.True(t, failed, key)
		assert.Contains(t, msg, "the operator's alone")
	}
	assert.Len(t, g.questions(), 1, "a refused setting never reaches the gate")

	structured[nodeOutput](t, root, "set_node_setting", map[string]any{"name": "unattended_tags", "yaml": "[upkeep]"})
	assert.Equal(t, []string{"upkeep"}, onDisk().UnattendedTags)
	assert.Equal(t, "pao.node_root.set_node_setting", g.questions()[1].Tool)
	structured[nodeOutput](t, admin, "set_node_setting", map[string]any{"name": "budget"})
	body, err := os.ReadFile(filepath.Join(dir, "pao.yaml"))
	require.NoError(t, err)
	assert.NotContains(t, string(body), "budget:", "no value removes the setting")
}

func TestSecretToolsAreOfferedOnlyAtNodeRootAndSayWhereTheValueGoes(t *testing.T) {
	url, dir, _, g := nodeToolServer(t)
	for _, token := range []string{"a", "b", "o"} {
		names := listed(t, connect(t, url, token))
		for _, tool := range append(secretTools, nodeTool{name: ToolCheckSecret}) {
			assert.NotContains(t, names, tool.name, token)
		}
	}
	root := connect(t, url, "r")
	names := listed(t, root)
	for _, tool := range append(secretTools, nodeTool{name: ToolCheckSecret}) {
		assert.Contains(t, names, tool.name)
	}
	out := structured[secretOutput](t, root, nodeadmin.KindCreateSecret, map[string]any{"name": "gh", "yaml": "file: secrets/gh\n"})
	assert.Equal(t, config.NoteRestart, out.Note)
	assert.Contains(t, out.Fill, filepath.Join(dir, "secrets", "gh"))
	failed, msg := toolText(t, root, nodeadmin.KindCreateSecret, map[string]any{"name": "other", "yaml": "file: /etc/passwd\n"})
	require.True(t, failed)
	assert.Contains(t, msg, "outside the node's secrets directory")

	require.NoError(t, os.MkdirAll(filepath.Join(dir, "secrets"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "secrets", "gh"), []byte("v4lue"), 0o600))
	res := structured[nodeadmin.SecretCheck](t, root, ToolCheckSecret, map[string]any{"name": "gh"})
	assert.True(t, res.OK, res.Problems)
	qs := g.questions()
	assert.Equal(t, "pao.node_root.create_secret", qs[0].Tool)
	assert.Equal(t, "pao.node_root.check_secret", qs[len(qs)-1].Tool)

	removed := structured[secretOutput](t, root, nodeadmin.KindRemoveSecret, map[string]any{"name": "gh"})
	assert.Empty(t, removed.Fill)
}
