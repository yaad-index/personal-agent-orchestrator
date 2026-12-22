//go:build linux && contract && spike

package codex

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

// The harness owns both home directories and holds the subscription lock.
// Only retry this exact move before a successor has been allowed to run.
func recoverFixtureLogin(from, to string, expected os.FileInfo) error {
	valid := func(info os.FileInfo) bool {
		return info != nil && info.Mode().IsRegular() && info.Mode().Perm()&0077 == 0 &&
			info.Sys().(*syscall.Stat_t).Nlink == 1 && os.SameFile(info, expected)
	}
	src, srcErr := os.Lstat(from)
	dst, dstErr := os.Lstat(to)
	switch {
	case errors.Is(srcErr, os.ErrNotExist) && valid(dst):
		return nil
	case valid(src) && errors.Is(dstErr, os.ErrNotExist):
		return unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE)
	default:
		return errors.New("cannot establish the location of the renewed login")
	}
}

func TestInterruptedLoginMove(t *testing.T) {
	for _, state := range []string{"before", "after", "both", "missing", "substituted", "symlink", "linked", "public"} {
		t.Run(state, func(t *testing.T) {
			dir := t.TempDir()
			src, dst, other := filepath.Join(dir, "src"), filepath.Join(dir, "dst"), filepath.Join(dir, "other")
			require.NoError(t, os.WriteFile(src, []byte("fixture"), 0600))
			expected, err := os.Lstat(src)
			require.NoError(t, err)
			switch state {
			case "before", "after":
				if state == "after" {
					require.NoError(t, os.Rename(src, dst))
				}
				require.NoError(t, recoverFixtureLogin(src, dst, expected))
				require.NoFileExists(t, src)
				got, err := os.Lstat(dst)
				require.NoError(t, err)
				require.True(t, os.SameFile(expected, got))
				return
			case "both":
				require.NoError(t, os.WriteFile(dst, []byte("other"), 0600))
			case "missing":
				require.NoError(t, os.Remove(src))
			case "substituted":
				require.NoError(t, os.Rename(src, other))
				require.NoError(t, os.WriteFile(dst, []byte("other"), 0600))
			case "symlink":
				require.NoError(t, os.Rename(src, other))
				require.NoError(t, os.Symlink(other, dst))
			case "linked":
				require.NoError(t, os.Link(src, other))
			case "public":
				require.NoError(t, os.Chmod(src, 0644))
			}
			before, err := os.ReadDir(dir)
			require.NoError(t, err)
			require.Error(t, recoverFixtureLogin(src, dst, expected))
			after, err := os.ReadDir(dir)
			require.NoError(t, err)
			require.Equal(t, before, after)
		})
	}
}
