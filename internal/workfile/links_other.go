//go:build !unix

package workfile

import "io/fs"

// NoFollow is the open flag that refuses a link as the last part of a path;
// none where there is no such flag.
const NoFollow = 0

// NoBlock is the open flag that never waits to open; none where there is no
// such flag.
const NoBlock = 0

// Links is how many names a file has. Where it cannot be told, a file is taken
// to have one.
func Links(fs.FileInfo) uint64 { return 1 }
