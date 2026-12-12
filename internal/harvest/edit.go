package harvest

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
)

// Only the operator changes a harvest, as only the operator deletes one: it
// adds a file, deletes one, or names the harvest (ADR-0095). A file is never
// written in place: one is added at a path no file has, or deleted. Each
// change is recorded on the harvest.

// ErrExists is an added file at a path the harvest already has a file or a
// directory at.
var ErrExists = errors.New("the harvest already has a file at that path")

// ErrTooBig is an added file that would take the harvest over its limits.
var ErrTooBig = errors.New("the file would take the harvest over its limits")

// ErrBadPath is a path that is not a file's place inside a harvest.
var ErrBadPath = errors.New("a path is relative, inside the harvest, and names a file: no '..', no leading '/', no empty part")

// ErrBadLabel is a label that is not one short line of text.
var ErrBadLabel = fmt.Errorf("a label is one line of text, at most %d characters", MaxLabel)

// MaxLabel bounds a harvest's label, in characters.
const MaxLabel = 100

// filePath checks p as the path of a file in a harvest.
func filePath(p string) error {
	if p == "" || p == "." || strings.Contains(p, "\\") || path.Clean(p) != p || !filepath.IsLocal(filepath.FromSlash(p)) {
		return ErrBadPath
	}
	return nil
}

// change runs edit on the manifest of id, under the store's lock, and writes
// the manifest it leaves. Only the operator may.
func (s *Store) change(who access.Subject, id string, edit func(*Manifest, *os.Root, Change) error) (Manifest, error) {
	if who.Kind != access.KindOperator {
		return Manifest{}, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.load(id)
	if err != nil {
		return Manifest{}, err
	}
	files, err := os.OpenRoot(filepath.Join(s.root, id, "files"))
	if err != nil {
		return Manifest{}, err
	}
	defer func() { _ = files.Close() }()
	if err := edit(&m, files, Change{Time: s.now().UTC(), By: requesterName(who)}); err != nil {
		return Manifest{}, err
	}
	if err := replaceManifest(filepath.Join(s.root, id), m); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

// replaceManifest writes m as dir's manifest in one step: a reader sees the
// old one or the new one, never part of either.
func replaceManifest(dir string, m Manifest) error {
	tmp := filepath.Join(dir, ".manifest.json.new")
	if err := writeManifest(tmp, m); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, "manifest.json"))
}

// AddFile adds the file at p to harvest id with what r holds, and returns the
// harvest as it is now. A path the harvest has a file or a directory at is
// ErrExists; a file that would take the harvest over its limits is ErrTooBig,
// and nothing is added.
func (s *Store) AddFile(who access.Subject, id, p string, r io.Reader) (Manifest, error) {
	if err := filePath(p); err != nil {
		return Manifest{}, err
	}
	return s.change(who, id, func(m *Manifest, files *os.Root, c Change) error {
		if len(m.Files) >= s.maxFiles {
			return ErrTooBig
		}
		for _, f := range m.Files {
			if f.Path == p || strings.HasPrefix(f.Path, p+"/") || strings.HasPrefix(p, f.Path+"/") {
				return ErrExists
			}
		}
		rel := filepath.FromSlash(p)
		if dir := filepath.Dir(rel); dir != "." {
			if err := files.MkdirAll(dir, 0o700); err != nil {
				return err
			}
		}
		out, err := files.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			// No file the harvest lists is there, so what is in the way is
			// a directory: an empty one, as the run left it, gives way.
			if files.Remove(rel) != nil {
				return ErrExists
			}
			out, err = files.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		}
		if err != nil {
			return err
		}
		room := s.maxBytes - m.Bytes
		n, err := io.Copy(out, io.LimitReader(r, room+1))
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err == nil && n > room {
			err = ErrTooBig
		}
		if err != nil {
			_ = files.Remove(rel)
			return err
		}
		m.Files = append(m.Files, File{Path: p, Size: n, Added: &c.Time})
		m.Bytes += n
		c.Op, c.Path = ChangeAdd, p
		m.Changes = append(m.Changes, c)
		return nil
	})
}

// DeleteFile deletes the file at p from harvest id, and returns the harvest as
// it is now. Only a file the manifest lists is deleted.
func (s *Store) DeleteFile(who access.Subject, id, p string) (Manifest, error) {
	return s.change(who, id, func(m *Manifest, files *os.Root, c Change) error {
		i := slices.IndexFunc(m.Files, func(f File) bool { return f.Path == p })
		if i < 0 {
			return ErrNotFound
		}
		if err := filePath(p); err != nil {
			return err
		}
		if err := files.Remove(filepath.FromSlash(p)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		// The directories it leaves empty go with it; one still holding
		// something stops the climb.
		for dir := path.Dir(p); dir != "."; dir = path.Dir(dir) {
			if files.Remove(filepath.FromSlash(dir)) != nil {
				break
			}
		}
		m.Bytes -= m.Files[i].Size
		m.Files = slices.Delete(m.Files, i, i+1)
		c.Op, c.Path = ChangeDelete, p
		m.Changes = append(m.Changes, c)
		return nil
	})
}

// SetLabel names harvest id, or with an empty label takes its name away, and
// returns the harvest as it is now.
func (s *Store) SetLabel(who access.Subject, id, label string) (Manifest, error) {
	label = strings.TrimSpace(label)
	if len([]rune(label)) > MaxLabel || strings.ContainsFunc(label, unicode.IsControl) {
		return Manifest{}, ErrBadLabel
	}
	return s.change(who, id, func(m *Manifest, _ *os.Root, c Change) error {
		m.Label = label
		c.Op, c.Label = ChangeLabel, label
		m.Changes = append(m.Changes, c)
		return nil
	})
}
