package workdir

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// The folders, under the node's state folder, that hold the agents' workdirs
// and, beside them, their temp folders (#1153). The names differ by more than
// a letter, so neither is taken for the other.
const (
	WorkdirsDir    = "temp"
	TempFoldersDir = "agent-tmp"
)

// TempDir returns the directory the named agent's temp folder lives in, and
// whether the provisioner keeps temp folders at all (#1153). The folder is
// beside the agent's workdir, under TempRoot, never inside it, so a harvest
// never takes it. It does not check that the name is valid.
func (p *Provisioner) TempDir(name string) (string, bool) {
	if p.TempRoot == "" {
		return "", false
	}
	return filepath.Join(p.TempRoot, name), true
}

// MakeTemp creates the named agent's temp folder, empty and private to the
// node user, and returns its path; empty when the provisioner keeps none. A
// folder a run before left under that name is removed first, so an agent
// never starts with another's temp files: the caller makes sure no session of
// that name still runs.
func (p *Provisioner) MakeTemp(name string) (string, error) {
	dir, ok := p.TempDir(name)
	if !ok {
		return "", nil
	}
	if !namePattern.MatchString(name) {
		return "", fmt.Errorf("%w: agent name %q", ErrBadSource, name)
	}
	if err := os.MkdirAll(p.TempRoot, 0o700); err != nil {
		return "", err
	}
	if err := removeAll(dir); err != nil {
		return "", fmt.Errorf("remove the temp folder left at %s: %w", dir, err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

// RemoveTemp deletes the named agent's temp folder and everything in it.
// Removing one that does not exist, or with no temp root, is not an error.
// Nothing in it is harvested: callers harvest the workdir first.
func (p *Provisioner) RemoveTemp(name string) error {
	dir, ok := p.TempDir(name)
	if !ok {
		return nil
	}
	if !namePattern.MatchString(name) {
		return fmt.Errorf("%w: agent name %q", ErrBadSource, name)
	}
	return removeAll(dir)
}

// Temps lists the names of the agents that have a temp folder.
func (p *Provisioner) Temps() ([]string, error) {
	if p.TempRoot == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(p.TempRoot)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() && namePattern.MatchString(e.Name()) {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

// removeAll is os.RemoveAll that also removes what an agent left
// unwritable: tools make read-only trees in a temp folder (Go's module
// downloads are), which os.RemoveAll alone cannot empty.
func removeAll(dir string) error {
	err := os.RemoveAll(dir)
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, werr error) error {
		if werr == nil && d.IsDir() {
			_ = os.Chmod(path, 0o700)
		}
		return nil
	})
	return os.RemoveAll(dir)
}
