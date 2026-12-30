package codex

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// TestMemoryScope pins that Codex's private memory works in whatever mode the
// agent runs, and that an earlier launch's rollouts are kept for it but left
// out of the conversation.
func TestMemoryScope(t *testing.T) {
	for _, mode := range []core.Mode{core.ModeAsk, core.ModePlan, core.ModeAuto, core.ModeSkip} {
		t.Run(string(mode), func(t *testing.T) { checkMemoryScope(t, mode) })
	}
}

func checkMemoryScope(t *testing.T, mode core.Mode) {
	p, l := fixture(t, t.TempDir())
	p.Mode = mode
	p.Startup.Command += memoryOption
	dir := p.Transcript.Path
	live := filepath.Join(dir, "live")
	memories := filepath.Join(live, "memories")
	launch := func() {
		_, err := (Adapter{}).Command(p, l)
		require.NoError(t, err)
		require.True(t, memoryMatches(p, l))
	}
	launch()
	config, err := os.ReadFile(filepath.Join(live, "config.toml"))
	require.NoError(t, err)
	require.Contains(t, string(config), "memories = true")
	for _, name := range []string{"sessions", "memories", "memory-state"} {
		require.NoError(t, os.MkdirAll(filepath.Join(live, name), 0700))
	}
	summary := filepath.Join(memories, "memory_summary.md")
	require.NoError(t, os.WriteFile(summary, []byte("private"), 0600))
	db := filepath.Join(live, "memory-state", "state.sqlite")
	require.NoError(t, os.WriteFile(db, []byte("private"), 0600))
	rollout := func(id string) string {
		path := filepath.Join(live, "sessions", "rollout-"+id+".jsonl")
		require.NoError(t, os.WriteFile(path, []byte(rolloutMeta(id, p.Workdir, `"cli"`)), 0600))
		return path
	}
	first := rollout(firstThread)
	launch()
	require.FileExists(t, first)
	require.FileExists(t, db)
	_, err = (Reader{}).LocateTranscript(dir)
	require.ErrorIs(t, err, os.ErrNotExist)
	second := rollout(secondThread)
	got, err := (Reader{}).LocateTranscript(dir)
	require.NoError(t, err)
	require.Equal(t, second, got)
	launch()
	b, err := os.ReadFile(summary)
	require.NoError(t, err)
	require.Equal(t, "private", string(b))
}

func TestRejectUnsafeMemory(t *testing.T) {
	p, l := fixture(t, t.TempDir())
	p.Mode = core.ModeAuto
	p.Startup.Command += memoryOption
	a := Adapter{}
	_, err := a.Command(p, l)
	require.NoError(t, err)
	require.NoError(t, os.Symlink(t.TempDir(), filepath.Join(p.Transcript.Path, "live", "memory-state")))
	_, err = a.Command(p, l)
	require.Error(t, err)
	require.NoError(t, os.Remove(filepath.Join(p.Transcript.Path, indexName)))
	_, err = (Reader{}).LocateTranscript(p.Transcript.Path)
	require.Error(t, err)
}

func TestMemoryEnabledByProfile(t *testing.T) {
	p, l := fixture(t, t.TempDir())
	p.Mode = core.ModeAuto
	launch := func(want string) {
		_, err := (Adapter{}).Command(p, l)
		require.NoError(t, err)
		require.True(t, memoryMatches(p, l))
		b, err := os.ReadFile(filepath.Join(p.Transcript.Path, "live", "config.toml"))
		require.NoError(t, err)
		require.Contains(t, string(b), "memories = "+want)
		if want == "false" {
			require.NotContains(t, string(b), "generate_memories = true")
		}
	}
	launch("false")
	original := p.Startup.Command
	p.Startup.Command += memoryOption
	require.False(t, memoryMatches(p, l))
	launch("true")
	p.Startup.Command = original
	require.False(t, memoryMatches(p, l))
	launch("false")
}

// TestCodexRefusesAMemoryMount pins that no codex agent is given a memory
// folder: its private home goes away before Codex could extract from it.
func TestCodexRefusesAMemoryMount(t *testing.T) {
	p, l := fixture(t, t.TempDir())
	l.Memory = filepath.Join(p.Workdir, "project", ".MEMORY")
	l.MemorySource = t.TempDir()
	require.Error(t, (Adapter{}).CheckMemoryMount(p))
	require.False(t, memoryMatches(p, l), "a matching alias cannot authorize adoption")
	_, err := (Adapter{}).Command(p, l)
	require.ErrorContains(t, err, "launch profiles")
}
