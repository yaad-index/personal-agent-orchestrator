package daemon

import (
	"fmt"
	"os"
	"testing"

	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/egresstest"
	"github.com/yaad-index/personal-agent-orchestrator/internal/tmux/tmuxtest"
)

// TestMain gives the package's tests a home and a tmux of their own, so what
// their agents' backends keep in a home stays out of the user's running them.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "pao-daemon-home-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := os.Setenv("HOME", home); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := tmuxtest.Main(m)
	egresstest.CleanupSandboxBinary()
	_ = os.RemoveAll(home)
	os.Exit(code)
}
