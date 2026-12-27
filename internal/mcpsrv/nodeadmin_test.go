package mcpsrv

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/nodeadmin"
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

func TestNodeTools(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pao.yaml")
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "people", "op"), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "people", "op", "index.yaml"), []byte("operator: true\n"), 0600))
	require.NoError(t, os.WriteFile(path, []byte(`node: n1
profiles_dir: profiles
state_dir: state
token_env: PAO_TOKEN
tags:
  upkeep: {node: admin}
  keys: {node: root}
`), 0600))
	cfg, err := config.Load(path)
	require.NoError(t, err)
	live := config.NewLive(cfg)
	g := &lockedGate{allow: true}
	svc := &nodeadmin.Service{Store: config.NewStore(path, config.Loader{}, live), Gate: g,
		Carries: func(name string) []string { return []string{name} },
		TierOf:  func(tags []string) config.NodeTier { return live.Orchestrator().NodeTierOf(tags) }}
	url := serve(t, sampleOps, staticResolver{"a": access.Agent("upkeep"), "r": access.Agent("keys"), "b": access.Agent("basic"), "o": access.Operator}, WithNodeAdmin(svc, nil))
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
