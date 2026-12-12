package daemon

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

// TestATemporaryAgentARestartLeftIsEndedByPaoAndItsNameSpawnedAgain runs
// ADR-0084 on a real node: a temporary agent outlives a restart as a session
// pao has no record of, as one an older pao spawned does (ADR-0093). Spawning
// its name again is refused with how to end it; the operator's kill ends its
// session and harvests and removes its workdir; the name then spawns afresh.
func TestATemporaryAgentARestartLeftIsEndedByPaoAndItsNameSpawnedAgain(t *testing.T) {
	n := startTempNode(t, map[string]string{"fake": goodRecipe("fake")}, config.Temp{})
	ctx := context.Background()
	_, err := n.client.Spawn(ctx, "fake", "test", "", "")
	require.NoError(t, err)
	workdir := filepath.Join(n.stateDir, "temp", "test")
	require.NoError(t, os.WriteFile(filepath.Join(workdir, "notes.txt"), []byte("before the restart"), 0o600))

	n.stop(t)
	require.NoError(t, os.Remove(filepath.Join(n.stateDir, "temps.json")))
	n.run(t)

	_, err = exec.Command("tmux", "-L", n.sock, "has-session", "-t", "=pao-test").CombinedOutput()
	require.NoError(t, err, "its session outlived the restart and was left running")
	assert.FileExists(t, filepath.Join(workdir, "notes.txt"), "and its workdir, which that session works in")

	_, err = n.client.Spawn(ctx, "fake", "test", "", "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "pao kill test", "refused, saying how to end it")
	assert.Contains(t, err.Error(), "409", "as a conflict")
	assert.FileExists(t, filepath.Join(workdir, "notes.txt"), "and nothing touched")

	k, err := n.client.Kill(ctx, "test", false)
	require.NoError(t, err)
	assert.True(t, k.Harvest.Complete)
	assert.False(t, k.WorkdirKept)
	_, err = exec.Command("tmux", "-L", n.sock, "has-session", "-t", "=pao-test").CombinedOutput()
	assert.Error(t, err, "its session is ended")
	assert.NoDirExists(t, workdir, "its workdir harvested and removed")
	files := make([]string, 0, len(k.Harvest.Files))
	for _, f := range k.Harvest.Files {
		files = append(files, f.Path)
	}
	assert.Contains(t, files, "notes.txt", "what it wrote is in the harvest")

	_, err = n.client.Spawn(ctx, "fake", "test", "", "")
	require.NoError(t, err, "the name spawns afresh")
	assert.NoFileExists(t, filepath.Join(workdir, "notes.txt"))
}

// TestAtStartAWorkdirWhoseSessionIsGoneIsHarvestedAndRemoved: a temporary
// agent's session ended while pao was down, so its workdir is no one's. The
// next start harvests and removes it; a live session's workdir is left.
func TestAtStartAWorkdirWhoseSessionIsGoneIsHarvestedAndRemoved(t *testing.T) {
	n := startTempNode(t, map[string]string{"fake": goodRecipe("fake")}, config.Temp{})
	ctx := context.Background()
	for _, name := range []string{"gone", "busy"} {
		_, err := n.client.Spawn(ctx, "fake", name, "", "")
		require.NoError(t, err)
	}
	n.stop(t)
	out, err := exec.Command("tmux", "-L", n.sock, "kill-session", "-t", "=pao-gone").CombinedOutput()
	require.NoError(t, err, string(out))
	n.run(t)

	assert.NoDirExists(t, filepath.Join(n.stateDir, "temp", "gone"), "its session is gone: harvested and removed")
	assert.DirExists(t, filepath.Join(n.stateDir, "temp", "busy"), "its session runs: left as it is")
	hs, err := os.ReadDir(filepath.Join(n.stateDir, "harvest"))
	require.NoError(t, err)
	var names []string
	for _, h := range hs {
		names = append(names, h.Name())
	}
	assert.True(t, strings.Contains(strings.Join(names, " "), "gone"), "the harvest is kept: %v", names)
}
