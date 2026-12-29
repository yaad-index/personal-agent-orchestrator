//go:build unix

package egress

import (
	"os"
	"syscall"
)

// dirID is the device and inode of the folder at path, not following a
// link; ok is false when it is not a folder or cannot be told.
func dirID(path string) (dev, ino uint64, ok bool) {
	st, err := os.Lstat(path)
	if err != nil || !st.IsDir() {
		return 0, 0, false
	}
	s, isStat := st.Sys().(*syscall.Stat_t)
	if !isStat {
		return 0, 0, false
	}
	// Dev is not uint64 on every platform.
	return uint64(s.Dev), uint64(s.Ino), true
}

// removeDir removes the empty folder at path and nothing else: unlike
// os.Remove it never unlinks a file, so a file put there after the folder
// was checked survives.
func removeDir(path string) error {
	if err := syscall.Rmdir(path); err != nil {
		return &os.PathError{Op: "rmdir", Path: path, Err: err}
	}
	return nil
}
