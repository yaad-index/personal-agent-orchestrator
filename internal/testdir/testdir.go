// Package testdir makes directories for tests whose paths are short enough to
// hold unix sockets, so the suite runs the same under a long TMPDIR or in a
// deep working directory, as in a confined agent's sandbox, as in CI.
package testdir

import (
	"os"
	"testing"
)

// maxBase is the longest temporary directory New builds under. A unix
// socket's path is limited to 108 bytes, and tests name sockets several
// levels below the directory they are given, so a longer TMPDIR falls back
// to /tmp.
const maxBase = 32

// New makes a fresh directory with a short path: under the temporary
// directory when that is short, else under /tmp. The caller removes it.
func New(prefix string) (string, error) {
	base := os.TempDir()
	if len(base) > maxBase {
		base = "/tmp"
	}
	return os.MkdirTemp(base, prefix)
}

// Short is New for one test: a fresh short directory, removed when the test
// ends. Use it, not t.TempDir, for a directory a socket is made in, since
// t.TempDir's path carries the test's name.
func Short(t testing.TB) string {
	t.Helper()
	dir, err := New("t")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}
