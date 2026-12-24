//go:build linux && contract && spike

package codex

import (
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// Exercise the configured adapter, the real CLI and the confined PAO launch
// with synthetic provider responses. A second agent gets only the tag folder.
func TestConfiguredMemory(t *testing.T) {
	planPrerequisites(t)
	bin := os.Getenv("PAO_TEST_CODEX_BIN")
	if bin == "" {
		t.Skip("requires native Codex executable")
	}
	root, fact := t.TempDir(), rand.Text()
	require.NoError(t, os.Mkdir(filepath.Join(root, "notes"), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "memory_summary.md"), []byte("v1\n"+fact+"\n"), 0600))
	for _, name := range []string{"private", "tag", "next"} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			_, _, native := npmFixture(t, home)
			require.NoError(t, exec.Command("cp", bin, native).Run())
			m := &modeTrial{mode: core.ModeAuto, assigned: true, home: home, memoryFact: fact, memoryFolder: root}
			if name == "private" {
				m.memoryFolder = ""
				m.memoryFact = rand.Text()
			}
			runConfiguredCLI(t, "shell", nil, m)
		})
	}
}
