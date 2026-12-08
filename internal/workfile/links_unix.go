//go:build unix

package workfile

import (
	"io/fs"
	"syscall"
)

// NoFollow is the open flag that refuses a link as the last part of a path.
const NoFollow = syscall.O_NOFOLLOW

// Links is how many names a file has; 1 when it cannot be told.
func Links(info fs.FileInfo) uint64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Nlink)
	}
	return 1
}
