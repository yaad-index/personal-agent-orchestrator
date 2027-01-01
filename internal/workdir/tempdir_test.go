package workdir

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestATempFolderIsMadeFreshBesideTheWorkdirsAndRemoved(t *testing.T) {
	root := t.TempDir()
	p := &Provisioner{Root: filepath.Join(root, "temp"), TempRoot: filepath.Join(root, "tmp")}
	dir, err := p.MakeTemp("agent-1")
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(root, "tmp", "agent-1"), dir)
	fi, err := os.Stat(dir)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), fi.Mode().Perm())

	require.NoError(t, os.WriteFile(filepath.Join(dir, "left"), nil, 0o600))
	dir, err = p.MakeTemp("agent-1")
	require.NoError(t, err)
	ents, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Empty(t, ents, "what a run before left is gone")

	// A read-only tree, as Go's module downloads leave, is removed too.
	ro := filepath.Join(dir, "a", "b")
	require.NoError(t, os.MkdirAll(ro, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(ro, "f"), nil, 0o400))
	require.NoError(t, os.Chmod(ro, 0o500))
	require.NoError(t, os.Chmod(filepath.Dir(ro), 0o500))
	names, err := p.Temps()
	require.NoError(t, err)
	assert.Equal(t, []string{"agent-1"}, names)
	require.NoError(t, p.RemoveTemp("agent-1"))
	assert.NoDirExists(t, dir)
	require.NoError(t, p.RemoveTemp("agent-1"), "removing one that is gone is no error")
}

func TestATempFolderNeedsAValidNameAndARoot(t *testing.T) {
	root := t.TempDir()
	p := &Provisioner{Root: filepath.Join(root, "temp"), TempRoot: filepath.Join(root, "tmp")}
	_, err := p.MakeTemp("../x")
	require.ErrorIs(t, err, ErrBadSource)
	require.ErrorIs(t, p.RemoveTemp("../x"), ErrBadSource)

	none := &Provisioner{Root: filepath.Join(root, "temp")}
	dir, err := none.MakeTemp("agent-1")
	require.NoError(t, err)
	assert.Empty(t, dir, "no temp root keeps none")
	_, ok := none.TempDir("agent-1")
	assert.False(t, ok)
	names, err := none.Temps()
	require.NoError(t, err)
	assert.Empty(t, names)
}
