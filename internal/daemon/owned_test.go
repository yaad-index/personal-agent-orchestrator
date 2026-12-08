package daemon

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

func TestAnAgentOwnsItsWorkdirButNotPaosPlacesInIt(t *testing.T) {
	base := t.TempDir()
	broad := filepath.Join(base, "home")
	for _, d := range []string{"src", "pao/state/temp/tmp-a", "pao/agents", "elsewhere"} {
		require.NoError(t, os.MkdirAll(filepath.Join(broad, d), 0o700))
	}
	reg := registry.New()
	require.NoError(t, reg.Add(core.Profile{Name: "wide", Workdir: broad}))
	require.NoError(t, reg.Add(core.Profile{Name: "tmp-a", Workdir: filepath.Join(broad, "pao/state/temp/tmp-a")}))
	require.NoError(t, reg.Add(core.Profile{Name: "rel", Workdir: "relative/dir"}))
	require.NoError(t, reg.Add(core.Profile{Name: "state", Workdir: filepath.Join(broad, "pao/state")}))
	o := ownedFiles{roots: agentRoots(reg, ""), kept: []string{".claude"}, fences: func() []string {
		return []string{filepath.Join(broad, "pao/state"), filepath.Join(broad, "pao/agents"), filepath.Join(broad, "pao/pao.yaml"), "", filepath.Join(base, "secret.txt")}
	}}

	for _, c := range []struct {
		agent, path string
		want        bool
		why         string
	}{
		{"wide", filepath.Join(broad, "src/x.go"), true, "its own file"},
		{"wide", filepath.Join(broad, "pao/state/policy.json"), false, "pao's state inside its workdir"},
		{"wide", filepath.Join(broad, "pao/state/temp/tmp-a/x"), false, "another agent's workdir, in pao's state"},
		{"wide", filepath.Join(broad, "pao/agents/wide.yaml"), false, "its own agent file, whose tags it would raise"},
		{"wide", filepath.Join(broad, "pao/pao.yaml"), false, "pao's configuration"},
		{"wide", filepath.Join(broad, ".claude/settings.json"), false, "its backend's settings"},
		{"tmp-a", filepath.Join(broad, "pao/state/temp/tmp-a/x.txt"), true, "a temporary agent's workdir is inside pao's state, and is its own"},
		{"tmp-a", filepath.Join(broad, "pao/state/policy.json"), false, "but not the rest of the state"},
		{"state", filepath.Join(broad, "pao/state/x"), false, "a workdir that is pao's state owns nothing"},
		{"rel", "relative/dir/x", false, "a workdir that is not absolute"},
		{"nobody", filepath.Join(broad, "src/x.go"), false, "an agent the node does not run"},
	} {
		assert.Equal(t, c.want, o.Owns(c.agent, c.path), "%s: %s %s", c.why, c.agent, c.path)
	}
}

func TestAWorkdirThatIsPaosConfigurationDirectoryOwnsNothing(t *testing.T) {
	dir := t.TempDir()
	reg := registry.New()
	require.NoError(t, reg.Add(core.Profile{Name: "a", Workdir: dir}))
	o := ownedFiles{roots: agentRoots(reg, ""), fences: paoPlaces(config.Orchestrator{StateDir: filepath.Join(dir, "state")}, filepath.Join(dir, "pao.yaml"), nil)}
	assert.False(t, o.Owns("a", filepath.Join(dir, "x.txt")))
}

func TestAnAgentOwnsItsInboxButNotAnothersNorTheRestOfTheState(t *testing.T) {
	base := t.TempDir()
	state := filepath.Join(base, "state")
	inboxes := filepath.Join(state, inboxDir)
	for _, d := range []string{"work", "state/inbox/a", "state/inbox/ab", "state/inbox/b"} {
		require.NoError(t, os.MkdirAll(filepath.Join(base, d), 0o700))
	}
	// A sibling's inbox, planted: the file is there to be reached for.
	sibling := filepath.Join(inboxes, "b", "photo.jpg")
	require.NoError(t, os.WriteFile(sibling, []byte("not yours"), 0o600))
	require.NoError(t, os.Symlink(sibling, filepath.Join(inboxes, "a", "link.jpg")))
	reg := registry.New()
	require.NoError(t, reg.Add(core.Profile{Name: "a", Workdir: filepath.Join(base, "work")}))
	require.NoError(t, reg.Add(core.Profile{Name: "far", Node: "n2"}))
	o := ownedFiles{roots: agentRoots(reg, inboxes), kept: []string{".claude"}, fences: func() []string { return []string{state} }}

	for _, c := range []struct {
		agent, path string
		want        bool
		why         string
	}{
		{"a", filepath.Join(inboxes, "a", "photo.jpg"), true, "a file in its own inbox, inside pao's state"},
		{"a", filepath.Join(inboxes, "a", "sub", "x.txt"), true, "a new file in a new directory of its inbox"},
		{"a", filepath.Join(base, "work", "x.txt"), true, "its workdir still"},
		{"a", sibling, false, "a sibling's inbox"},
		{"a", filepath.Join(inboxes, "ab", "x"), false, "a sibling whose name its own begins"},
		{"a", filepath.Join(inboxes, "a", "link.jpg"), false, "a link in its inbox to a sibling's file"},
		{"a", filepath.Join(inboxes, "a"), false, "its inbox itself"},
		{"a", filepath.Join(inboxes, "x"), false, "the inboxes' own directory"},
		{"a", filepath.Join(state, "policy.json"), false, "the rest of pao's state"},
		{"a", filepath.Join(inboxes, "a", "..", "b", "photo.jpg"), false, "out of its inbox by .."},
		{"far", filepath.Join(inboxes, "far", "x"), false, "an agent of another node has no inbox here"},
		{"nobody", filepath.Join(inboxes, "nobody", "x"), false, "an agent the node does not run"},
	} {
		assert.Equal(t, c.want, o.Owns(c.agent, c.path), "%s: %s %s", c.why, c.agent, c.path)
	}
}

// TestAWriteInTheAgentsOwnWorkdirIsAllowedUnaskedOnARealNode asks the node's
// gate as the agent's hook does: a write in its workdir is allowed by it; one
// into pao's state, which this test node keeps inside that workdir, and one
// outside are put to the operator.
func TestAWriteInTheAgentsOwnWorkdirIsAllowedUnaskedOnARealNode(t *testing.T) {
	n := startNode(t, map[string]string{"a": ""})
	wd := n.dir
	d := decisionWithin(t, askGate(t, n, "Write", `{"file_path":"`+filepath.Join(wd, "notes", "x.md")+`","content":"hi"}`))
	assert.True(t, d.Allow)
	assert.Equal(t, "workdir", d.Via)
	d = decisionWithin(t, askGate(t, n, "Edit", `{"file_path":"`+filepath.Join(wd, "agent.sh")+`","old_string":"a","new_string":"b"}`))
	assert.Equal(t, "workdir", d.Via, "an existing file")

	for _, p := range []string{filepath.Join(n.stateDir, "policy.json"), filepath.Join(filepath.Dir(wd), "outside.txt")} {
		res := askGate(t, n, "Write", `{"file_path":"`+p+`","content":"x"}`)
		id := nextQuestion(t, n)
		require.NoError(t, n.client.Decide(context.Background(), id, "deny", "no"))
		d := decisionWithin(t, res)
		assert.False(t, d.Allow, p)
		assert.Equal(t, "operator", d.Via, "put to the operator: %s", p)
	}
}
