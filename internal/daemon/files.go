package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mcpsrv"
	"github.com/yaad-index/personal-agent-orchestrator/internal/workfile"
)

// ownFiles are pao's file tools on an agent's own files (ADR-0086). pao copies,
// moves and removes them itself, each through the directory it is in, opened
// as an os.Root, so nothing it does reaches past that directory, whatever a
// link in it says by the time it acts.
type ownFiles struct{ owned ownedFiles }

var _ mcpsrv.Files = ownFiles{}

// errExists refuses a copy or a move onto a path that is already there.
var errExists = errors.New("there is already something at that path")

func (f ownFiles) Owns(who access.Subject, path string) bool {
	return who.Kind == access.KindAgent && f.owned.Owns(who.Name, path)
}

// place is where path is in a directory who owns.
func (f ownFiles) place(who access.Subject, path string) (root, rel string, err error) {
	if who.Kind != access.KindAgent {
		return "", "", fmt.Errorf("%s: %w", path, mcpsrv.ErrNotOwned)
	}
	root, rel, ok := f.owned.Place(who.Name, path)
	if !ok {
		return "", "", fmt.Errorf("%s: %w", path, mcpsrv.ErrNotOwned)
	}
	return root, rel, nil
}

func (f ownFiles) Copy(_ context.Context, who access.Subject, from, to string) error {
	src, dst, err := f.pair(who, from, to)
	if err != nil {
		return err
	}
	defer src.close()
	defer dst.close()
	return copyIn(src, dst)
}

func (f ownFiles) Move(_ context.Context, who access.Subject, from, to string) error {
	src, dst, err := f.pair(who, from, to)
	if err != nil {
		return err
	}
	defer src.close()
	defer dst.close()
	if src.dir == dst.dir {
		if err := makeParent(dst); err != nil {
			return err
		}
		// A new name for the same file, which never takes the place of one
		// already there; the old name then goes.
		err := src.root.Link(src.rel, dst.rel)
		switch {
		case err == nil:
			return src.root.Remove(src.rel)
		case errors.Is(err, fs.ErrExist):
			return fmt.Errorf("%s: %w", to, errExists)
		}
		// Another file system, or one without links: copied, as below.
	}
	if err := copyIn(src, dst); err != nil {
		return err
	}
	return src.root.Remove(src.rel)
}

func (f ownFiles) Remove(_ context.Context, who access.Subject, path string) error {
	dir, rel, err := f.place(who, path)
	if err != nil {
		return err
	}
	r, err := f.open(who, dir, rel)
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	info, err := r.Lstat(rel)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s: not a file", path)
	}
	return r.Remove(rel)
}

// rooted is a path in a directory opened as an os.Root.
type rooted struct {
	dir, rel string
	root     *os.Root
}

func (r rooted) close() { _ = r.root.Close() }

// pair places from and to in the directories who owns and opens them.
func (f ownFiles) pair(who access.Subject, from, to string) (src, dst rooted, err error) {
	sdir, srel, err := f.place(who, from)
	if err != nil {
		return rooted{}, rooted{}, err
	}
	ddir, drel, err := f.place(who, to)
	if err != nil {
		return rooted{}, rooted{}, err
	}
	sr, err := f.open(who, sdir, srel)
	if err != nil {
		return rooted{}, rooted{}, err
	}
	dr, err := f.open(who, ddir, drel)
	if err != nil {
		_ = sr.Close()
		return rooted{}, rooted{}, err
	}
	return rooted{sdir, srel, sr}, rooted{ddir, drel, dr}, nil
}

// makeParent makes the directories missing on the way to dst.
func makeParent(dst rooted) error {
	if parent := filepath.Dir(dst.rel); parent != "." {
		return dst.root.MkdirAll(parent, 0o777)
	}
	return nil
}

// copyIn copies the regular file src to dst, a new file, with src's mode. A
// copy that fails leaves nothing at dst.
func copyIn(src, dst rooted) (err error) {
	// A named pipe would block the open; it opens at once and is refused below.
	in, err := src.root.OpenFile(src.rel, os.O_RDONLY|workfile.NoFollow|workfile.NoBlock, 0)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || workfile.Links(info) > 1 {
		return fmt.Errorf("%s: not a file of its own", filepath.Join(src.dir, src.rel))
	}
	if err := makeParent(dst); err != nil {
		return err
	}
	out, err := dst.root.OpenFile(dst.rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%s: %w", filepath.Join(dst.dir, dst.rel), errExists)
	}
	if err != nil {
		return err
	}
	defer func() {
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			_ = dst.root.Remove(dst.rel)
		}
	}()
	_, err = io.Copy(out, in)
	return err
}

func (f ownFiles) open(who access.Subject, dir, rel string) (*os.Root, error) {
	if f.owned.openRoot == nil {
		return os.OpenRoot(dir)
	}
	r, err := f.owned.openRoot(who.Name, dir)
	if err != nil {
		return nil, err
	}
	// Place resolved host links even for agents without mounts. Reject any
	// symlink now visible, whether introduced by a race or by a mount,
	// since it could lead into .git or another protected directory.
	for p := rel; p != "."; p = filepath.Dir(p) {
		info, err := r.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			_ = r.Close()
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 || (p == rel && (!info.Mode().IsRegular() || workfile.Links(info) > 1)) {
			_ = r.Close()
			return nil, mcpsrv.ErrNotOwned
		}
	}
	return r, nil
}
