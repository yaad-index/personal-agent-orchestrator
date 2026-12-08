//go:build !unix

package workfile

import "io/fs"

// links is how many names a file has. Where it cannot be told, a file is taken
// to have one.
func links(fs.FileInfo) uint64 { return 1 }
