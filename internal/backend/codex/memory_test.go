package codex

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// TestMemoryScope pins that an agent's memory folder is used in whatever mode
// it runs: the sandbox, not the mode, is what holds it to its mount.
func TestMemoryScope(t *testing.T) {
	for _, mode := range []core.Mode{core.ModeAsk, core.ModePlan, core.ModeAuto, core.ModeSkip} {
		t.Run(string(mode), func(t *testing.T) { checkMemoryScope(t, mode) })
	}
}

// TestAnUnconfinedAgentHasNoMemoryFolder pins that an agent set unconfined,
// which has no mount to reach a memory folder through, is refused one.
func TestAnUnconfinedAgentHasNoMemoryFolder(t *testing.T) {
	p, l := fixture(t, t.TempDir())
	p.Startup.Command += memoryOption
	p.Unconfined = true
	_, err := (Adapter{}).Command(p, l)
	require.NoError(t, err, "with no memory folder it starts")
	l.Memory = filepath.Join(p.Workdir, "project", "notes")
	l.MemorySource = t.TempDir()
	_, err = (Adapter{}).Command(p, l)
	require.ErrorContains(t, err, "codex memory requires a writable tag mount")
	require.False(t, memoryMatches(p, l), "nor is it ready")
	p.Unconfined = false
	_, err = (Adapter{}).Command(p, l)
	require.NoError(t, err, "sandboxed, the same folder is its")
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
	l.Memory = filepath.Join(p.Workdir, "project", "notes")
	l.MemorySource = t.TempDir()
	launch()
	require.NoFileExists(t, db)
	require.NoFileExists(t, first)
	archives, err := filepath.Glob(filepath.Join(dir, "history-*", "memory-state", "state.sqlite"))
	require.NoError(t, err)
	require.Len(t, archives, 1)
	target, err := os.Readlink(memories)
	require.NoError(t, err)
	require.Equal(t, l.Memory, target)
	require.NoFileExists(t, filepath.Join(l.MemorySource, "memory_summary.md"))
	l.MemorySource = t.TempDir()
	require.False(t, memoryMatches(p, l))
	launch()
	l.Memory, l.MemorySource = "", ""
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
	l.MemorySource = t.TempDir()
	l.Memory = filepath.Dir(p.Workdir)
	_, err = a.Command(p, l)
	require.Error(t, err)
	l.Memory = filepath.Join(p.Workdir, "project")
	require.NoError(t, os.Symlink(t.TempDir(), filepath.Join(l.MemorySource, "notes")))
	_, err = a.Command(p, l)
	require.Error(t, err)
	l.Memory, l.MemorySource = "", ""
	require.NoError(t, os.Symlink(t.TempDir(), filepath.Join(p.Transcript.Path, "live", "memory-state")))
	_, err = a.Command(p, l)
	require.Error(t, err)
	require.NoError(t, os.Remove(filepath.Join(p.Transcript.Path, indexName)))
	_, err = (Reader{}).LocateTranscript(p.Transcript.Path)
	require.Error(t, err)
}

func TestMemoryEnabledByProfileOrMount(t *testing.T) {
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
	l.Memory = filepath.Join(p.Workdir, "project", "notes")
	l.MemorySource = t.TempDir()
	require.False(t, memoryMatches(p, l))
	launch("true")
	target, err := os.Readlink(filepath.Join(p.Transcript.Path, "live", "memories"))
	require.NoError(t, err)
	require.Equal(t, l.Memory, target)
	launch("true")
	l.Memory, l.MemorySource = "", ""
	require.False(t, memoryMatches(p, l))
	launch("false")
}

func TestMemoryMountRequiresConfinedConfiguredAgent(t *testing.T) {
	p, l := fixture(t, t.TempDir())
	l.Memory = filepath.Join(p.Workdir, "project", ".MEMORY")
	l.MemorySource = t.TempDir()
	l.MCPURL = "http://localhost/mcp"
	_, err := (Adapter{}).Command(p, l)
	require.NoError(t, err)
	require.True(t, memoryMatches(p, l))
	p.Provisioned = true
	require.False(t, memoryMatches(p, l), "a matching alias cannot authorize adoption by a profile")
	_, err = (Adapter{}).Command(p, l)
	require.ErrorContains(t, err, "read-only profiles")
	p.Provisioned = false
	p.Unconfined = true
	_, err = (Adapter{}).Command(p, l)
	require.ErrorContains(t, err, "writable tag mount")
}

func TestMemoryAdoptionRechecksSource(t *testing.T) {
	p, l := fixture(t, t.TempDir())
	l.Memory = filepath.Join(p.Workdir, "project", "notes")
	l.MemorySource = t.TempDir()
	_, err := (Adapter{}).Command(p, l)
	require.NoError(t, err)
	require.True(t, memoryMatches(p, l))

	// The private alias and scope still match after a mount writer
	// substitutes a link for the summary.
	summary := filepath.Join(l.MemorySource, "memory_summary.md")
	require.NoError(t, os.Symlink(filepath.Join(t.TempDir(), "outside"), summary))
	require.False(t, memoryMatches(p, l))
	require.NoError(t, os.Remove(summary))
	require.NoError(t, os.WriteFile(summary, []byte("ordinary memory"), 0600))
	require.True(t, memoryMatches(p, l))
}
