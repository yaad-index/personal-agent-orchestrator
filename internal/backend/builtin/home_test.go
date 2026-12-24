package builtin

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// Both ways of supplying a harness home must separate agents and preserve
// state across launches. A backend may refuse a second owner of a workdir.
func TestHarnessHome(t *testing.T) {
	table := Table()
	for name := range table {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			launch := func(agent, work string) (string, error) {
				t.Helper()
				p := core.Profile{Backend: name, Name: agent, Workdir: work}
				own, ok, err := table.HarnessHome(p, home)
				require.NoError(t, err)
				if ok {
					require.Empty(t, own.Shown)
					require.Contains(t, own.Env, "CLAUDE_CONFIG_DIR="+own.Dir)
					return own.Dir, nil
				}
				// Codex assigns the native home at launch and binds it per session.
				require.Equal(t, "codex", name, "declare how this adapter supplies a private home")
				p.Inherit = []string{"mcp", "skills", "instructions", "settings"}
				p.Startup = core.Startup{Command: "codex", ReadyPattern: "for shortcuts", ReadyTimeout: 8 * time.Second}
				p.Transcript = core.Transcript{Format: name, Path: table.TranscriptDirs()[name](home, p)}
				start, err := table.Command(p, backend.Launch{Home: home, MCPServer: "pao", Hook: "false", HookTimeout: 10 * time.Second})
				if err != nil {
					return "", err
				}
				rw, _ := table.HomeBinds(p, home)
				require.Len(t, rw, 1)
				require.Contains(t, start.Env, "CODEX_HOME="+rw[0])
				return rw[0], nil
			}
			work := t.TempDir()
			first, err := launch("first", work)
			require.NoError(t, err)
			rel, err := filepath.Rel(home, first)
			require.NoError(t, err)
			require.True(t, filepath.IsLocal(rel))
			require.NotEqual(t, ".", rel)
			const marker = "contract-state"
			require.NoError(t, os.WriteFile(filepath.Join(first, marker), []byte("first"), 0600))
			second, err := launch("second", t.TempDir())
			require.NoError(t, err)
			for _, dir := range []string{first, second} {
				require.NotEqual(t, home, dir)
				info, err := os.Stat(dir)
				require.NoError(t, err)
				require.True(t, info.IsDir())
				require.Zero(t, info.Mode().Perm()&0077)
			}
			_, err = os.Stat(filepath.Join(second, marker))
			require.ErrorIs(t, err, os.ErrNotExist)
			peer, err := launch("peer", work)
			if name == "codex" {
				require.ErrorContains(t, err, "workspace belongs to a different agent")
			} else {
				require.NoError(t, err)
				require.NotEqual(t, first, peer)
			}
			again, err := launch("first", work)
			require.NoError(t, err)
			require.Equal(t, first, again)
			data, err := os.ReadFile(filepath.Join(again, marker))
			require.NoError(t, err)
			require.Equal(t, "first", string(data))
		})
	}
}
