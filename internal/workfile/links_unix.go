//go:build unix

package workfile

import (
	"io/fs"
	"syscall"
)

// NoFollow is the open flag that refuses a link as the last part of a path.
const NoFollow = syscall.O_NOFOLLOW

// NoBlock is the open flag that never waits to open: a named pipe opens at
// once, to be refused as no file, rather than waiting for a writer.
const NoBlock = syscall.O_NONBLOCK

// Links is how many names a file has; 1 when it cannot be told.
func Links(info fs.FileInfo) uint64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Nlink)
	}
	return 1
}
