// Package tmuxtest gives a test binary a tmux of its own, so the suite runs
// the same in a confined agent's sandbox as in CI.
package tmuxtest

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/yaad-index/personal-agent-orchestrator/internal/testdir"
)

// sessionEnv are the variables a pao agent's session holds: tmux's own and
// those pao gives the agent. A suite run by an agent inherits them, and a
// tmux server a test starts would hand them on to its sessions.
var sessionEnv = []string{"TMUX", "TMUX_PANE", "PAO_AGENT", "PAO_AGENT_TOKEN", "PAO_GATE_SOCKET", "PAO_MCP_URL", "PAO_SESSION_LABEL"}

// maxSocket is the longest socket path tmux takes: the 108 bytes of a unix
// socket's address, less the terminating NUL.
const maxSocket = 107

// maxLabel is the longest -L label the suite gives tmux: "pao-daemon-test-"
// and a nanosecond clock.
const maxLabel = 35

// dirLimit is the longest TMUX_TMPDIR that holds the suite's sockets: tmux
// puts them at $TMUX_TMPDIR/tmux-<uid>/<label>.
func dirLimit() int {
	return maxSocket - len(fmt.Sprintf("/tmux-%d/", os.Getuid())) - maxLabel
}

// unusable says why Main found no socket directory for tmux, nil when it did
// or did not run.
var unusable error

// Need skips a test that runs real tmux where it cannot: tmux is not
// installed, or Main found no directory short enough for its sockets.
func Need(t testing.TB) {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	if unusable != nil {
		t.Skip("tmux has no socket directory: ", unusable)
	}
}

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
	dir, err := testdir.Within("p", dirLimit())
	if err != nil {
		// The tests that need tmux skip (Need); the rest of the package
		// still runs.
		unusable = err
		fmt.Fprintln(os.Stderr, "tmuxtest: tests that run tmux skip:", err)
		return m.Run()
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if err := os.Setenv("TMUX_TMPDIR", filepath.Clean(dir)); err != nil {
		fmt.Fprintln(os.Stderr, "tmuxtest:", err)
		return 1
	}
	return m.Run()
}
