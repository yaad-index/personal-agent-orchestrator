// Package testdir makes directories for tests whose paths are short enough to
// hold unix sockets, so the suite runs the same under a long TMPDIR or in a
// deep working directory, as in a confined agent's sandbox, as in CI.
package testdir

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// maxBase is the longest temporary directory New prefers to build under. A
// unix socket's path is limited to 108 bytes, and tests name sockets several
// levels below the directory they are given, so a longer TMPDIR is tried
// after /tmp.
const maxBase = 32

// maxDir is the longest directory New hands out. Tests name sockets up to
// about 50 bytes below it, so a longer one could not hold them.
const maxDir = 56

// shortBase is the short directory tried when TMPDIR is long. A sandbox may
// have no /tmp, or one it cannot write; New then keeps to TMPDIR.
var shortBase = "/tmp"

// New makes a fresh directory with a path short enough for a socket below
// it: under the temporary directory when that is short, else under /tmp,
// else under the temporary directory when the new directory's path still
// fits. It fails only when none of them gives one. The caller removes it.
func New(prefix string) (string, error) {
	return Within(prefix, maxDir)
}

// Within is New for a caller that knows how long the socket paths below the
// directory get: the directory's path is at most limit bytes long.
func Within(prefix string, limit int) (string, error) {
	tmp := os.TempDir()
	bases := []string{shortBase, tmp}
	if len(tmp) <= maxBase {
		bases = []string{tmp}
	}
	var errs []error
	for _, base := range bases {
		dir, err := os.MkdirTemp(base, prefix)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if len(dir) > limit {
			_ = os.RemoveAll(dir)
			errs = append(errs, fmt.Errorf("%s is longer than %d bytes", dir, limit))
			continue
		}
		return dir, nil
	}
	return "", fmt.Errorf("no directory short enough to hold a unix socket: %w", errors.Join(errs...))
}

// Short is New for one test: a fresh short directory, removed when the test
// ends. Use it, not t.TempDir, for a directory a socket is made in, since
// t.TempDir's path carries the test's name. Where no such directory can be
// made, the test is skipped with the reason.
func Short(t testing.TB) string {
	t.Helper()
	dir, err := New("t")
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// OutsideGit makes a temporary directory whose ancestors cannot make it
// Git-sourced, even when TMPDIR is inside a checkout. Tests can still
// initialize a repository in the directory itself.
// It changes the process environment, so neither the test nor its parents may run in parallel.
func OutsideGit(t testing.TB) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
	return dir
}
