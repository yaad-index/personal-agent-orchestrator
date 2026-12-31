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

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
)

// writeElsewhere is what the gate decides on agent's write outside its
// workdir: an action only its mode decides.
func writeElsewhere(t *testing.T, n *node, agent string) gate.Decision {
	t.Helper()
	d, err := gate.Ask(context.Background(), n.gateSock, gate.Call{Token: n.agentToken(agent), Tool: "Write", Input: json.RawMessage(`{"file_path":"/tmp/elsewhere/x","content":"y"}`)})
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
	n := startNodeWith(t, map[string]string{"boss": ""}, func(dir, script string, cfg *testConfig) {
		rdir := filepath.Join(dir, "profiles")
		require.NoError(t, os.MkdirAll(rdir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(rdir, "fake.yaml"), []byte(strings.ReplaceAll(goodProfileYAML("fake"), "@@SCRIPT@@", script)), 0o600))
		cfg.Orchestrator.ProfilesDir = rdir
		cfg.Orchestrator.Tags = map[string]config.Bundle{"careful": {Mode: core.ModeAsk}}
	}, confine)
	ctx := context.Background()
	_, err := n.client.SpawnAs(ctx, apitypes.SpawnRequestJSON{Profile: "fake", Name: "tmp-a", Mode: "auto"})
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
	assert.Equal(t, apitypes.AgentModeJSON{Set: "plan", Mode: "plan"}, m)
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
	_, err = n.client.ChangeAgentTags(ctx, "tmp-a", apitypes.TagChangeJSON{Add: []string{"careful"}})
	require.NoError(t, err)
	m, err = n.client.AgentMode(ctx, "tmp-a")
	require.NoError(t, err)
	assert.Equal(t, apitypes.AgentModeJSON{Set: "auto", Mode: "ask", From: []string{"careful"}}, m, "a tag that narrows it is named")
	a, _ = nodeAgent(t, n, "tmp-a")
	assert.Equal(t, []string{"ask", "auto"}, []string{a.Mode, a.ModeSet})
	assert.Equal(t, []string{"careful"}, a.ModeFrom)

	_, err = n.client.SpawnAs(ctx, apitypes.SpawnRequestJSON{Profile: "fake", Name: "tmp-b", Mode: "yolo"})
	assert.ErrorContains(t, err, "400")
	_, err = n.client.SetAgentMode(ctx, "tmp-a", "yolo")
	assert.ErrorContains(t, err, "400")
	_, err = n.client.SetAgentMode(ctx, "tmp-a", "")
	assert.ErrorContains(t, err, "400", "setting is to a mode")
	_, err = n.client.SetAgentMode(ctx, "ghost", "auto")
	assert.ErrorContains(t, err, "404")
}
