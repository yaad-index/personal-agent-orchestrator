package testdir

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// useBases points TMPDIR and the short base at the given directories for one
// test.
func useBases(t *testing.T, tmp, short string) {
	t.Helper()
	t.Setenv("TMPDIR", tmp)
	old := shortBase
	shortBase = short
	t.Cleanup(func() { shortBase = old })
}

// scratch is a fresh directory under /tmp, the short base the tests build
// their bases in.
func scratch(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "b")
	if err != nil {
		t.Skip("no writable /tmp:", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// mkdir makes a directory whose path is exactly n bytes long.
func mkdir(t *testing.T, base string, n int) string {
	t.Helper()
	dir := base + "/" + strings.Repeat("d", n-len(base)-1)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func within(t *testing.T, dir, base string) {
	t.Helper()
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	assert.Equal(t, filepath.Clean(base), filepath.Dir(dir))
	assert.DirExists(t, dir)
	assert.LessOrEqual(t, len(dir), maxDir)
}

func TestAShortTempDirIsUsedAsItIs(t *testing.T) {
	short := scratch(t)
	useBases(t, short, filepath.Join(short, "missing"))
	dir, err := New("x")
	require.NoError(t, err)
	within(t, dir, short)
}

func TestALongTempDirGivesWayToTheShortBase(t *testing.T) {
	short := scratch(t)
	useBases(t, mkdir(t, short, 40), short)
	dir, err := New("x")
	require.NoError(t, err)
	within(t, dir, short)
}

// A sandbox may have no /tmp at all; a TMPDIR too long to be preferred but
// short enough to hold the sockets is then used, not refused.
func TestWithoutTheShortBaseALongTempDirThatFitsIsUsed(t *testing.T) {
	short := scratch(t)
	long := mkdir(t, short, 40)
	useBases(t, long, filepath.Join(short, "missing"))
	dir, err := New("x")
	require.NoError(t, err)
	within(t, dir, long)
}

func TestWhenNothingFitsNewSaysWhyAndShortSkips(t *testing.T) {
	short := scratch(t)
	useBases(t, mkdir(t, short, 90), filepath.Join(short, "missing"))
	_, err := New("x")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no directory short enough to hold a unix socket")

	var skipped bool
	t.Run("short", func(t *testing.T) {
		defer func() { skipped = t.Skipped() }()
		Short(t)
		t.Error("Short returned a directory")
	})
	assert.True(t, skipped, "Short skips the test")
}
