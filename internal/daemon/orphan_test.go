package daemon

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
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

// TestAtStartAnAgentWhoseSessionIsGoneIsTakenBackStopped: the session of an
// agent the operator launched ended while pao was down. The next start takes
// it back stopped from its record, its workdir kept and nothing harvested
// (ADR-0121 point 7); a live session's agent is taken back running. A task
// one-off's workdir is still harvested and removed, as
// TestATasksOneOffWhoseSessionIsGoneIsStillReclaimed has it.
func TestAtStartAnAgentWhoseSessionIsGoneIsTakenBackStopped(t *testing.T) {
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

	assert.DirExists(t, filepath.Join(n.stateDir, "temp", "gone"), "its session is gone, but it is taken back with its home")
	assert.DirExists(t, filepath.Join(n.stateDir, "temp", "busy"), "its session runs: left as it is")
	gone, ok := agentByName(t, n, "gone")
	require.True(t, ok)
	assert.Equal(t, "stopped", gone.State)
	busy, ok := agentByName(t, n, "busy")
	require.True(t, ok)
	assert.Equal(t, "running", busy.State)
	hs, err := n.client.Harvests(ctx, "")
	require.NoError(t, err)
	assert.Empty(t, hs, "nothing was harvested")
}
