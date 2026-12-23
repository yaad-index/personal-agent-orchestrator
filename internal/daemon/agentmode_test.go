package daemon

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// writeElsewhere is what the gate decides on agent's write outside its
// workdir: an action only its mode decides.
func writeElsewhere(t *testing.T, n *node, agent string) gate.Decision {
	t.Helper()
	d, err := gate.Ask(context.Background(), n.gateSock, gate.Request{Agent: agent, Tool: "Write", Input: json.RawMessage(`{"file_path":"/tmp/elsewhere/x","content":"y"}`)})
	require.NoError(t, err)
	return d
}

// TestATempAgentKeepsAChangedModeOverARestart pins
// ADR-0094 point 6 for a temporary agent: the operator launches it in a mode,
// changes the mode while it runs, from its next call, and a restart takes the
// agent back in the mode it was changed to. A tag that narrows is shown as
// what the mode in effect is taken from.
func TestATempAgentKeepsAChangedModeOverARestart(t *testing.T) {
	confine, confines := confining(t)
	n := startNodeWith(t, map[string]string{"boss": ""}, func(dir, script string, cfg *config.Config) {
		rdir := filepath.Join(dir, "recipes")
		require.NoError(t, os.MkdirAll(rdir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(rdir, "fake.yaml"), []byte(strings.ReplaceAll(goodRecipe("fake"), "@@SCRIPT@@", script)), 0o600))
		cfg.Orchestrator.RecipesDir = rdir
		cfg.Orchestrator.Tags = map[string]config.Bundle{"careful": {Mode: core.ModeAsk}}
	}, confine)
	ctx := context.Background()
	_, err := n.client.SpawnAs(ctx, local.SpawnRequestJSON{Recipe: "fake", Name: "tmp-a", Mode: "auto"})
	require.NoError(t, err)
	a, ok := nodeAgent(t, n, "tmp-a")
	require.True(t, ok)
	assert.Equal(t, "auto", a.Mode)
	assert.Equal(t, "auto", a.ModeSet)
	assert.Equal(t, !confines, a.ModeUnconfined)
	if confines {
		d := writeElsewhere(t, n, "tmp-a")
		assert.True(t, d.Allow, "launched in auto, confined")
		assert.Equal(t, gate.ViaMode, d.Via)
	}

	m, err := n.client.SetAgentMode(ctx, "tmp-a", "plan")
	require.NoError(t, err)
	assert.Equal(t, local.AgentModeJSON{Set: "plan", Mode: "plan"}, m)
	d := writeElsewhere(t, n, "tmp-a")
	assert.False(t, d.Allow, "plan from its next call")
	assert.Equal(t, gate.ViaMode, d.Via)

	n.restart(t)
	m, err = n.client.AgentMode(ctx, "tmp-a")
	require.NoError(t, err)
	assert.Equal(t, "plan", m.Set, "a restart takes it back in the mode it was changed to")
	assert.False(t, writeElsewhere(t, n, "tmp-a").Allow)
	if confines {
		_, err = n.client.SetAgentMode(ctx, "tmp-a", "auto")
		require.NoError(t, err)
		d = writeElsewhere(t, n, "tmp-a")
		assert.True(t, d.Allow, "taken back in the confinement it was started in, so auto is in effect")
		assert.Equal(t, gate.ViaMode, d.Via)
	}

	_, err = n.client.SetAgentMode(ctx, "tmp-a", "auto")
	require.NoError(t, err)
	_, err = n.client.ChangeAgentTags(ctx, "tmp-a", local.TagChangeJSON{Add: []string{"careful"}})
	require.NoError(t, err)
	m, err = n.client.AgentMode(ctx, "tmp-a")
	require.NoError(t, err)
	assert.Equal(t, local.AgentModeJSON{Set: "auto", Mode: "ask", From: []string{"careful"}}, m, "a tag that narrows it is named")
	a, _ = nodeAgent(t, n, "tmp-a")
	assert.Equal(t, []string{"ask", "auto"}, []string{a.Mode, a.ModeSet})
	assert.Equal(t, []string{"careful"}, a.ModeFrom)

	_, err = n.client.SpawnAs(ctx, local.SpawnRequestJSON{Recipe: "fake", Name: "tmp-b", Mode: "yolo"})
	assert.ErrorContains(t, err, "400")
	_, err = n.client.SetAgentMode(ctx, "tmp-a", "yolo")
	assert.ErrorContains(t, err, "400")
	_, err = n.client.SetAgentMode(ctx, "tmp-a", "")
	assert.ErrorContains(t, err, "400", "setting is to a mode")
	_, err = n.client.SetAgentMode(ctx, "ghost", "auto")
	assert.ErrorContains(t, err, "404")
}

// TestAConfiguredAgentsModeIsSetInItsFile pins ADR-0094 point 6 for a
// configured agent: the mode is written to its file, the rest of it kept, so a
// restart keeps it, and applies from the agent's next call.
func TestAConfiguredAgentsModeIsSetInItsFile(t *testing.T) {
	var agents string
	no := false
	n := startNodeWith(t, map[string]string{"a": ""}, func(dir, script string, cfg *config.Config) {
		cfg.Orchestrator.Accounts = []config.Account{{Name: "local", Metered: &no}}
		cfg.Orchestrator.ProfilesDir = filepath.Join(dir, "profiles")
		cfg.Orchestrator.AgentsDir = filepath.Join(dir, "agents")
		agents = cfg.Orchestrator.AgentsDir
		require.NoError(t, os.MkdirAll(cfg.Orchestrator.ProfilesDir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(cfg.Orchestrator.ProfilesDir, "echo.yaml"), []byte("backend: claude-code\naccount: local\n"+
			"startup:\n  command: \"env TRANSCRIPT="+filepath.Join(dir, "transcripts", "b.jsonl")+" sh "+script+"\"\n"+
			"  ready_pattern: READY>\n  ready_timeout: 700ms\ntranscript:\n  format: claude-code\n"), 0o600))
	})
	ctx := context.Background()
	text := "# b keeps the notes\nname: b\nprofile: echo\nuser: alice\ntags: [alice]\nworkdir: " + n.dir + "\n" +
		"transcript:\n  path: " + filepath.Join(n.dir, "transcripts", "b.jsonl") + "\n"
	_, err := n.client.CreateProfile(ctx, text)
	require.NoError(t, err)
	m, err := n.client.AgentMode(ctx, "b")
	require.NoError(t, err)
	assert.Equal(t, local.AgentModeJSON{Mode: "ask"}, m, "none set")
	assert.False(t, writeElsewhere(t, n, "b").Allow)

	m, err = n.client.SetAgentMode(ctx, "b", "auto")
	require.NoError(t, err)
	assert.Equal(t, local.AgentModeJSON{Set: "auto", Mode: "auto", Unconfined: true}, m,
		"a session started unconfined does not become an auto one (ADR-0097 point 4)")
	d := writeElsewhere(t, n, "b")
	assert.False(t, d.Allow, "so it is asked, from its next call as from any other")
	assert.NotEqual(t, gate.ViaMode, d.Via)
	b, err := os.ReadFile(filepath.Join(agents, "b.yaml"))
	require.NoError(t, err)
	assert.Contains(t, string(b), "mode: auto", "written to its file, so a restart keeps it")
	assert.Contains(t, string(b), "# b keeps the notes", "and the rest of the file kept")
}

func TestAnAgentOnAnotherNodeHasItsModeSetThere(t *testing.T) {
	reg := registry.New()
	require.NoError(t, reg.Add(core.Profile{Name: "far", Node: "n-b", Mode: core.ModeAuto}))
	a := agentModer{reg: reg, view: modeView(reg, fixed(config.Orchestrator{}), func(string) bool { return true })}
	_, err := a.SetAgentMode(context.Background(), "far", "plan")
	assert.ErrorContains(t, err, "set its mode there")
	_, err = a.AgentMode(context.Background(), "far")
	assert.ErrorContains(t, err, "its mode is that node's")
	p, _, _ := reg.Lookup("far")
	assert.Equal(t, core.ModeAuto, p.Mode, "unchanged")
}
