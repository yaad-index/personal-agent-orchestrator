package control

import (
	"os"
	"testing"

	"github.com/yaad-index/personal-agent-orchestrator/internal/tmux/tmuxtest"
)

// TestMain runs the package's tests with a tmux of their own (see tmuxtest).
func TestMain(m *testing.M) {
	os.Exit(tmuxtest.Main(m))
}
