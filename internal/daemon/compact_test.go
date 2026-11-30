package daemon

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// compactingBackend answers each line it reads with an assistant turn at
// $TOKENS of context, and the line /compact with a compaction that leaves 5000,
// writing both to its transcript as Claude Code does; every line it reads is
// kept in $TRANSCRIPT.lines.
const compactingBackend = `#!/bin/bash
echo "READY>"
while IFS= read -r line; do
  printf '%s\n' "$line" >> "$TRANSCRIPT.lines"
  if [ "$line" = "/compact" ]; then
    printf '{"type":"system","subtype":"compact_boundary","content":"Conversation compacted","compactMetadata":{"postTokens":5000}}\n' >> "$TRANSCRIPT"
  else
    printf '{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"noted"}],"stop_reason":"end_turn","usage":{"input_tokens":10,"cache_read_input_tokens":%s}}}\n' "$TOKENS" >> "$TRANSCRIPT"
  fi
done
`

// TestAnAgentAtItsLimitIsPreparedThenCompacted runs an agent whose transcript
// is at 90% of its window, past its must-compact limit of 80%: it is sent its
// prep prompt as pao's notice, then, once that turn ends, the compact command,
// and the compaction is logged (ADR-0069 points 3 to 5).
func TestAnAgentAtItsLimitIsPreparedThenCompacted(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not installed")
	}
	logs := &lockedBuffer{}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })

	var transcript string
	n := startNodeWith(t, map[string]string{"bee": ""}, func(dir, _ string, cfg *config.Config) {
		script := filepath.Join(dir, "compacting.sh")
		require.NoError(t, os.WriteFile(script, []byte(compactingBackend), 0o700))
		transcript = cfg.Profiles[0].Transcript.Path
		require.NoError(t, os.WriteFile(transcript, []byte(`{"type":"assistant","message":{"role":"assistant","content":[],"stop_reason":"end_turn","usage":{"input_tokens":10,"cache_read_input_tokens":89990}}}`+"\n"), 0o600))
		cfg.Profiles[0].Startup.Command = fmt.Sprintf("env TRANSCRIPT=%s TOKENS=91000 bash %s", transcript, script)
		cfg.Profiles[0].Startup.ReadyTimeout = 10 * time.Second
		cfg.Profiles[0].Compact = core.CompactHowTo{Reader: "claude-code", Window: 100000, Command: "/compact"}
		cfg.Profiles[0].CompactPolicy = core.CompactPolicy{OK: 50, Must: 80, Prep: "write your notes"}
	}, func(o *Options) {
		o.CompactEvery = 10 * time.Millisecond
		o.CompactPrep = 10 * time.Second
		o.CompactWait = 10 * time.Second
	})
	require.NoError(t, n.client.AgentAction(context.Background(), "bee", "start"))

	var got []string
	require.Eventually(t, func() bool {
		b, err := os.ReadFile(transcript + ".lines")
		got = strings.Split(strings.TrimSpace(string(b)), "\n")
		return err == nil && len(got) == 2
	}, 15*time.Second, 20*time.Millisecond, "the agent is sent its prep prompt, then its compact command")
	assert.Equal(t, "[pao]: "+config.DefaultNotifyLabel+" write your notes", got[0], "the prep prompt is pao's labelled notice, from pao")
	assert.Equal(t, "/compact", got[1])

	require.Eventually(t, func() bool { return strings.Contains(logs.String(), "msg=compaction") }, 10*time.Second, 20*time.Millisecond)
	line := ""
	for _, l := range strings.Split(logs.String(), "\n") {
		if strings.Contains(l, "msg=compaction") {
			line = l
		}
	}
	for _, want := range []string{"agent=bee", "moment=must", "prepped=true", "before=90", "after=5", "done=true"} {
		assert.Contains(t, line, want)
	}
	time.Sleep(100 * time.Millisecond)
	b, err := os.ReadFile(transcript + ".lines")
	require.NoError(t, err)
	assert.Equal(t, 2, strings.Count(string(b), "\n"), "at 5% after, nothing more is due")
}
