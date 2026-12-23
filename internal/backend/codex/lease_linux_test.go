package codex

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

func TestWriterLease(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lease")
	require.NoError(t, os.Mkdir(path, 0700))
	dir, err := os.Open(path)
	require.NoError(t, err)
	defer func() { _ = dir.Close() }()
	info, err := dir.Stat()
	require.NoError(t, err)
	lease := writerLease{path: path, dir: info}
	pid := os.Getpid()
	require.False(t, lease.heldBy(pid))
	require.NoError(t, unix.Flock(int(dir.Fd()), unix.LOCK_SH))
	require.False(t, lease.heldBy(pid))
	require.NoError(t, unix.Flock(int(dir.Fd()), unix.LOCK_EX|unix.LOCK_NB))
	require.True(t, lease.heldBy(pid))
	require.False(t, lease.heldBy(0))
	require.False(t, writerLease{}.heldBy(pid))

	// A renamed directory still holds its lock, but another worker can
	// now acquire an independent lock at the original path.
	require.NoError(t, os.Rename(path, path+".old"))
	require.False(t, lease.heldBy(pid))
	require.NoError(t, os.Symlink(path+".old", path))
	require.False(t, lease.heldBy(pid))
	require.NoError(t, os.Remove(path))
	require.NoError(t, os.Mkdir(path, 0700))
	require.False(t, lease.heldBy(pid))
}
