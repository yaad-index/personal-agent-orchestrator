//go:build !unix

package egress

// dirID cannot tell a folder's identity here, so no mount point is ever
// known to be the one pao made, and none is removed.
func dirID(string) (dev, ino uint64, ok bool) { return 0, 0, false }
