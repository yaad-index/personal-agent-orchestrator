package codex

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

func TestWriterStamp(t *testing.T) {
	g, _ := inspectionFixture(t, func() {})
	p := core.Profile{Name: "worker", User: "alice", Account: "work", Backend: Name, Workdir: "/work", Mode: core.ModeAuto}
	p.Transcript.Path = t.TempDir()
	record := filepath.Join(t.TempDir(), "writer")
	w := writerPeer{}
	require.False(t, g.rememberWriter(t.Context(), p, &w, record))
	require.False(t, g.recheckWriter(t.Context(), p, &w, record))
	require.NoFileExists(t, record)
	require.True(t, g.verify(t.Context(), p.Workdir))
	g.rollout = "/rollout.jsonl"
	file, err := os.Stat("/proc/self/exe")
	require.NoError(t, err)
	w.native, w.pao = file, file
	w.lease.path = t.TempDir()
	w.lease.dir, err = os.Stat(w.lease.path)
	require.NoError(t, err)
	require.Empty(t, g.writerStamp(p, &w))
	w.bound = [3]processID{{10, 100}, {9, 99}, {8, 98}}
	stamp := g.writerStamp(p, &w)
	require.Len(t, stamp, 64)
	require.Equal(t, stamp, g.writerStamp(p, &w))
	for i := range w.bound {
		other := w
		other.bound[i].start++
		require.NotEqual(t, stamp, g.writerStamp(p, &other))
	}
	for _, change := range []func(*gateInspection){
		func(c *gateInspection) { c.rollout += "-other" },
		func(c *gateInspection) { c.account.workspace = "other" },
		func(c *gateInspection) { c.gate.timeout++ },
		func(c *gateInspection) { c.config.server = "other" },
		func(c *gateInspection) { c.bound = file },
	} {
		other := *g
		change(&other)
		require.NotEqual(t, stamp, other.writerStamp(p, &w))
	}
	p.Mode = core.ModeSkip
	require.NotEqual(t, stamp, g.writerStamp(p, &w))
	p.User = ""
	require.Empty(t, g.writerStamp(p, &w))
}
