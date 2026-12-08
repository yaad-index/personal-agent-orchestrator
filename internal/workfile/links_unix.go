//go:build unix

package workfile

import (
	"io/fs"
	"syscall"
)

// links is how many names a file has; 1 when it cannot be told.
func links(info fs.FileInfo) uint64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Nlink)
	}
	return 1
}
