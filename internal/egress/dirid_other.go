//go:build !unix

package egress

import (
	"errors"
	"os"
)

// dirID cannot tell a folder's identity here, so no mount point is ever
// known to be the one pao made, and none is removed.
func dirID(string) (dev, ino uint64, ok bool) { return 0, 0, false }

// removeDir has no folder-only removal here, so it removes nothing.
func removeDir(path string) error {
	return &os.PathError{Op: "rmdir", Path: path, Err: errors.ErrUnsupported}
}
