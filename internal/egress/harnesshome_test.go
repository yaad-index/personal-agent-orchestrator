package egress

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
)

// TestShowingTheUsersFilesLeavesNothingAtTheNextStart pins what is cleared
// from an agent's own home before it starts: a link to a user's file, and the
// empty file or folder a sandbox made to put one over, but nothing the agent
// wrote there itself.
func TestShowingTheUsersFilesLeavesNothingAtTheNextStart(t *testing.T) {
	dir := t.TempDir()
	at := func(n string) string { return filepath.Join(dir, n) }
	require.NoError(t, os.Symlink("/nowhere", at("link")))
	require.NoError(t, os.WriteFile(at("empty"), nil, 0o600))
	require.NoError(t, os.Mkdir(at("emptydir"), 0o700))
	require.NoError(t, os.WriteFile(at("own"), []byte("{}"), 0o600))
	require.NoError(t, os.MkdirAll(at("owndir/x"), 0o700))

	require.NoError(t, clearShown([]string{at("link"), at("empty"), at("emptydir"), at("own"), at("owndir"), at("missing")}))
	for _, gone := range []string{"link", "empty", "emptydir"} {
		_, err := os.Lstat(at(gone))
		assert.ErrorIs(t, err, os.ErrNotExist, gone)
	}
	assert.FileExists(t, at("own"), "what the agent wrote stays")
	assert.DirExists(t, at("owndir/x"))
}

func TestAnUnconfinedAgentIsShownTheUsersFilesByALink(t *testing.T) {
	dir, user := t.TempDir(), t.TempDir()
	from := filepath.Join(user, "settings.json")
	require.NoError(t, os.WriteFile(from, []byte("{}"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "CLAUDE.md"), []byte("mine"), 0o600))
	linkShown("a", []backend.Shown{{From: from, At: filepath.Join(dir, "settings.json")}, {From: from, At: filepath.Join(dir, "CLAUDE.md")}})
	target, err := os.Readlink(filepath.Join(dir, "settings.json"))
	require.NoError(t, err)
	assert.Equal(t, from, target)
	b, err := os.ReadFile(filepath.Join(dir, "CLAUDE.md"))
	require.NoError(t, err)
	assert.Equal(t, "mine", string(b), "a file of the agent's own there is left as it is")
}
