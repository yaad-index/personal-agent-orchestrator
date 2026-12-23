//go:build unix

package daemon

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestACopyRefusesANamedPipeWithoutWaiting(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o600))
	r, err := os.OpenRoot(dir)
	require.NoError(t, err)
	defer func() { _ = r.Close() }()
	done := make(chan error, 1)
	go func() { done <- copyIn(rooted{dir, "pipe", r}, rooted{dir, "copy", r}) }()
	select {
	case err := <-done:
		require.ErrorContains(t, err, "not a file of its own")
	case <-time.After(2 * time.Second):
		// Unblock the open so the goroutine ends with the test.
		w, werr := os.OpenFile(filepath.Join(dir, "pipe"), os.O_WRONLY|syscall.O_NONBLOCK, 0)
		if werr == nil {
			_ = w.Close()
		}
		t.Fatal("copying a named pipe waited for a writer")
	}
	assert.NoFileExists(t, filepath.Join(dir, "copy"))
}
