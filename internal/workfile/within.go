package workfile

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// Within reports whether target, an absolute path an agent's tool names, is a
// file the agent owns in workdir (ADR-0085): where it really is, through every
// symbolic link, is below workdir, and not in .git or a directory named in
// kept. A target that does not exist yet is judged by the deepest part of its
// path that does, so a new file is placed where it will really be written. An
// existing target must be a regular file with one name: a second hard link
// may be a file outside under another name. Anything that cannot be resolved
// is not within.
func Within(workdir, target string, kept []string) bool {
	if workdir == "" || !filepath.IsAbs(target) {
		return false
	}
	root, err := filepath.EvalSymlinks(workdir)
	if err != nil {
		return false
	}
	real, exists, ok := realPath(filepath.Clean(target))
	if !ok || !inside(root, real, kept) {
		return false
	}
	if exists {
		info, err := os.Lstat(real)
		if err != nil || !info.Mode().IsRegular() || Links(info) > 1 {
			return false
		}
	}
	return true
}

// realPath resolves the existing part of path through its links and puts back
// the part that does not exist yet. exists is whether all of it exists.
func realPath(path string) (real string, exists, ok bool) {
	var rest []string
	p := path
	for {
		_, err := os.Lstat(p)
		if err == nil {
			break
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", false, false
		}
		parent := filepath.Dir(p)
		if parent == p {
			return "", false, false
		}
		rest = append([]string{filepath.Base(p)}, rest...)
		p = parent
	}
	base, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", false, false
	}
	return filepath.Join(append([]string{base}, rest...)...), len(rest) == 0, true
}

// Real is where path really is, through every symbolic link: the existing part
// resolved and the part that does not exist yet put back. ok is false for a
// path that cannot be resolved.
func Real(path string) (string, bool) {
	real, _, ok := realPath(filepath.Clean(path))
	return real, ok
}
