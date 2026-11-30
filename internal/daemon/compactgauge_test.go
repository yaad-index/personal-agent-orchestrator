package daemon

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend/claudecode"
	"github.com/yaad-index/personal-agent-orchestrator/internal/compact"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

func usageLine(cacheRead int) string {
	return fmt.Sprintf(`{"type":"assistant","message":{"role":"assistant","content":[],"stop_reason":"end_turn","usage":{"input_tokens":10,"cache_read_input_tokens":%d}}}`+"\n", cacheRead)
}

func TestAFollowedAgentsContextIsReadFromItsTranscript(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "s.jsonl")
	require.NoError(t, os.WriteFile(path, []byte(usageLine(40000)), 0o600))
	f := &followers{ctx: context.Background(), seen: map[string]context.CancelFunc{}, gauge: &compact.Gauge{}}
	p := core.Profile{Name: "a", Transcript: core.Transcript{Format: claudecode.Format, Path: path},
		Compact: core.CompactHowTo{Reader: claudecode.Format, Window: 100000, Command: "/compact"}}

	rd := f.reader(p, path)
	u, ok := f.gauge.Latest("a")
	require.True(t, ok, "following starts at the end, so the reading already there is taken first")
	assert.InDelta(t, 40.01, u.Percent(), 1e-9)

	_, err := rd.Parse([]byte(usageLine(70000)))
	require.NoError(t, err)
	u, _ = f.gauge.Latest("a")
	assert.InDelta(t, 70.01, u.Percent(), 1e-9, "each assistant turn the follower reads is a reading")
	assert.Equal(t, uint64(2), u.Seq)

	f.Stop("a")
	_, ok = f.gauge.Latest("a")
	assert.False(t, ok, "an agent no longer followed has no reading")

	p.Name, p.Compact = "b", core.CompactHowTo{}
	rd = f.reader(p, path)
	_, err = rd.Parse([]byte(usageLine(70000)))
	require.NoError(t, err)
	_, ok = f.gauge.Latest("b")
	assert.False(t, ok, "a template that does not say how its context is read is not read")
	assert.IsType(t, claudecode.Reader{}, rd)
}
