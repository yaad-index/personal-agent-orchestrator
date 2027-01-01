package egress

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// An unconfined agent's TMPDIR is its own temp folder, in place of any the
// start gave it, so what its harness and tools write there goes with it
// (#1153).
func TestAnUnconfinedAgentsTMPDIRIsItsTempFolder(t *testing.T) {
	e, o := testPlane(t)
	e.off = true
	tmp := filepath.Join(o.StateDir, "agent-tmp", "standing")
	_, env, err := e.wrap(core.Profile{Name: "standing", TempDir: tmp}, "claude", []string{"TMPDIR=/tmp", "A=1"})
	require.NoError(t, err)
	t.Cleanup(func() { _ = e.Stop("standing") })
	assert.Equal(t, tmp, envVars(env)["TMPDIR"])
	assert.Equal(t, 1, strings.Count(strings.Join(env, "\n"), "TMPDIR="), "one TMPDIR, the agent's own")
	assert.DirExists(t, tmp, "made again if a restart lost it")
}

// An agent with no temp folder, as a configured one, keeps the TMPDIR it had.
func TestAnAgentWithNoTempFolderKeepsItsTMPDIR(t *testing.T) {
	e, _ := testPlane(t)
	e.off = true
	_, env, err := e.wrap(core.Profile{Name: "standing"}, "claude", []string{"TMPDIR=/elsewhere"})
	require.NoError(t, err)
	t.Cleanup(func() { _ = e.Stop("standing") })
	assert.Equal(t, "/elsewhere", envVars(env)["TMPDIR"])
}

// A confined agent's temp folder is its /tmp, and its /dev/shm a private
// capped tmpfs. The folder also stays in sight at its own path, inside the
// masked state folder, and its TMPDIR is that path, which a writable Codex
// shell's grant names (#1153).
func TestAConfinedAgentsTempFolderIsItsTmp(t *testing.T) {
	e, o := testPlane(t)
	require.NoError(t, e.Register("one-1"))
	t.Cleanup(func() { _ = e.Stop("one-1") })
	tmp := filepath.Join(o.StateDir, "agent-tmp", "one-1")
	cmd, env, err := e.wrap(core.Profile{Name: "one-1", Workdir: filepath.Join(o.StateDir, "temp", "one-1"), TempDir: tmp}, "claude", []string{"TMPDIR=/elsewhere"})
	require.NoError(t, err)
	assert.Contains(t, cmd, "--tmp '"+tmp+"'")
	assert.Contains(t, cmd, " --shm-size 1073741824 ")
	assert.Contains(t, cmd, "--keep '"+tmp+"'")
	assert.Equal(t, tmp, envVars(env)["TMPDIR"])
	assert.Equal(t, 1, strings.Count(strings.Join(env, "\n"), "TMPDIR="))
}

// A confined agent with no temp folder keeps the host's /tmp and /dev/shm.
func TestAConfinedAgentWithNoTempFolderKeepsTheHostsTmp(t *testing.T) {
	e, o := testPlane(t)
	require.NoError(t, e.Register("one-1"))
	t.Cleanup(func() { _ = e.Stop("one-1") })
	cmd, _, err := e.wrap(core.Profile{Name: "one-1", Workdir: filepath.Join(o.StateDir, "temp", "one-1")}, "claude", nil)
	require.NoError(t, err)
	assert.NotContains(t, cmd, "--tmp ")
	assert.NotContains(t, cmd, "--shm-size ")
}
