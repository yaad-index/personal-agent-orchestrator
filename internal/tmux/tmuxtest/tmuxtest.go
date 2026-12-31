// Package tmuxtest gives a test binary a tmux of its own, so the suite runs
// the same in a confined agent's sandbox as in CI.
package tmuxtest

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/yaad-index/personal-agent-orchestrator/internal/testdir"
)

// sessionEnv are the variables a pao agent's session holds: tmux's own and
// those pao gives the agent. A suite run by an agent inherits them, and a
// tmux server a test starts would hand them on to its sessions.
var sessionEnv = []string{"TMUX", "TMUX_PANE", "PAO_AGENT", "PAO_AGENT_TOKEN", "PAO_GATE_SOCKET", "PAO_MCP_URL", "PAO_SESSION_LABEL"}

// Main runs a package's tests with TMUX_TMPDIR set to a fresh private
// directory with a short path, and returns their exit code. tmux refuses a
// socket directory other users can read, and a sandbox can hand an agent a
// /tmp/tmux-<uid> it did not make that way; a directory of the run's own also
// keeps the tests' servers apart from the user's. The tests run as outside
// any agent's session, as they do in CI, even when an agent runs them.
func Main(m *testing.M) int {
	for _, v := range sessionEnv {
		if err := os.Unsetenv(v); err != nil {
			fmt.Fprintln(os.Stderr, "tmuxtest:", err)
			return 1
		}
	}
	dir, err := testdir.New("pt")
	if err != nil {
		// The tests that need tmux skip or fail on their own; the rest of
		// the package still runs.
		fmt.Fprintln(os.Stderr, "tmuxtest: tmux keeps its default socket directory:", err)
		return m.Run()
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if err := os.Setenv("TMUX_TMPDIR", filepath.Clean(dir)); err != nil {
		fmt.Fprintln(os.Stderr, "tmuxtest:", err)
		return 1
	}
	return m.Run()
}
