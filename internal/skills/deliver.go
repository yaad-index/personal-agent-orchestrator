package skills

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// Dir is where an agent's skills are copied, relative to its working
// directory (ADR-0070 point 4). pao owns it wholly.
const Dir = ".pao/skills"

// Delivery is one skill to deliver, and the source it is copied from.
type Delivery struct {
	Folder string // absolute folder to mount, if any
	Skill  Skill
	// From is the skill's file in its source.
	From string
	// Content holds the rendered file when prepared for a particular agent.
	Content []byte
}

// Read reads the bounded regular source unless already rendered.
func (d Delivery) Read() ([]byte, error) {
	if d.Content != nil {
		return d.Content, nil
	}
	return readRegular(d.From, MaxFile)
}

// Delivered is what a delivery changed.
type Delivered struct {
	// Changed is set when a file was written or removed.
	Changed bool
	// Sums identify each skill delivered, by name: a digest of its
	// description and its file, so a later delivery can tell what changed.
	Sums map[string]string
	// Block is why the instructions file was left as it was, when it was:
	// ErrDelimiters, or the file not being one pao may write. The skills
	// directory was brought up to date regardless.
	Block error
}

// Deliver makes the skills directory in workdir hold exactly ds, one file
// each, and the managed block of the instructions file (relative to workdir)
// list them, in order of name. With no ds, the directory and the block are
// removed. It writes only what would change. A link where the directory or
// the instructions file would be is refused, never followed.
func Deliver(workdir, instructions string, ds []Delivery) (Delivered, error) {
	ds = slices.Clone(ds)
	slices.SortFunc(ds, func(a, b Delivery) int { return strings.Compare(a.Skill.Name, b.Skill.Name) })
	out := Delivered{Sums: make(map[string]string, len(ds))}
	entries := make([]Entry, 0, len(ds))
	want := map[string][]byte{}
	for _, d := range ds {
		b, err := d.Read()
		if err != nil {
			return out, fmt.Errorf("skill %q: %w", d.Skill.Name, err)
		}
		name := d.Skill.Name + path.Ext(d.Skill.File)
		want[name] = b
		out.Sums[d.Skill.Name] = sum(d.Skill, b)
		entries = append(entries, Entry{Name: d.Skill.Name, Description: d.Skill.Description, Path: Dir + "/" + name, Folder: d.Folder != ""})
	}
	changed, err := syncDir(workdir, want)
	out.Changed = changed
	if err != nil {
		return out, err
	}
	wrote, err := writeBlock(workdir, instructions, Block(entries))
	out.Changed = out.Changed || wrote
	if err != nil {
		out.Block = err
	}
	return out, nil
}

// sum identifies a skill as delivered: a digest of its description and its
// file, so a later delivery can tell it changed.
func sum(s Skill, b []byte) string {
	h := sha256.New()
	h.Write([]byte(s.Description))
	h.Write([]byte{0})
	h.Write(b)
	return hex.EncodeToString(h.Sum(nil))
}

// Sums are what delivering ds would record, by name, as Deliver's Sums,
// read from their sources without writing anything.
func Sums(ds []Delivery) (map[string]string, error) {
	out := make(map[string]string, len(ds))
	for _, d := range ds {
		b, err := d.Read()
		if err != nil {
			return nil, fmt.Errorf("skill %q: %w", d.Skill.Name, err)
		}
		out[d.Skill.Name] = sum(d.Skill, b)
	}
	return out, nil
}

// syncDir makes workdir's skills directory hold exactly want, by file name.
func syncDir(workdir string, want map[string][]byte) (bool, error) {
	pao := filepath.Join(workdir, filepath.Dir(filepath.FromSlash(Dir)))
	dir := filepath.Join(workdir, filepath.FromSlash(Dir))
	for _, p := range []string{pao, dir} {
		fi, err := os.Lstat(p)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			if len(want) == 0 {
				return false, nil
			}
			if err := os.Mkdir(p, 0o755); err != nil {
				return false, err
			}
		case err != nil:
			return false, err
		case fi.Mode()&fs.ModeSymlink != 0 || !fi.IsDir():
			return false, fmt.Errorf("%s is not a directory pao may write: it is a link or a file", p)
		}
	}
	changed := false
	have, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	for _, e := range have {
		if _, ok := want[e.Name()]; ok && e.Type().IsRegular() {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return changed, err
		}
		changed = true
	}
	for _, name := range slices.Sorted(maps.Keys(want)) {
		p := filepath.Join(dir, name)
		if old, err := os.ReadFile(p); err == nil && bytes.Equal(old, want[name]) {
			continue
		}
		if err := writeAtomic(p, want[name], 0o644); err != nil {
			return changed, err
		}
		changed = true
	}
	if len(want) == 0 {
		if err := os.Remove(dir); err != nil {
			return changed, err
		}
		changed = true
		// .pao goes too, unless something else is in it
		_ = os.Remove(pao)
	}
	return changed, nil
}

// writeBlock makes the skills' managed block of workdir's instructions file
// block.
func writeBlock(workdir, instructions, block string) (bool, error) {
	return WriteBlock(workdir, instructions, skillsBlock, block)
}

// WriteBlock makes the managed block between d's delimiters of workdir's
// instructions file (relative to workdir) block, as Deliver does the skills'
// block: only if it would change, never through a link, and making the file
// only where there is a block to put in it. It reports whether it wrote.
func WriteBlock(workdir, instructions string, d Delims, block string) (bool, error) {
	p := filepath.Join(workdir, filepath.FromSlash(instructions))
	if err := noLinkTo(workdir, instructions); err != nil {
		return false, err
	}
	var old []byte
	mode := fs.FileMode(0o644)
	fi, err := os.Lstat(p)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// a new file, made only if there is a block to put in it
	case err != nil:
		return false, err
	case !fi.Mode().IsRegular():
		return false, fmt.Errorf("%s is not a regular file pao may write", instructions)
	default:
		mode = fi.Mode().Perm()
		if old, err = os.ReadFile(p); err != nil {
			return false, err
		}
	}
	next, err := RewriteIn(old, d, block)
	if err != nil {
		return false, err
	}
	if bytes.Equal(old, next) {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return false, err
	}
	return true, writeAtomic(p, next, mode)
}

// noLinkTo checks that no directory on the way from workdir to rel is a link.
func noLinkTo(workdir, rel string) error {
	p := workdir
	parts := strings.Split(filepath.Dir(filepath.FromSlash(rel)), string(filepath.Separator))
	for _, part := range parts {
		if part == "." {
			continue
		}
		p = filepath.Join(p, part)
		fi, err := os.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if fi.Mode()&fs.ModeSymlink != 0 || !fi.IsDir() {
			return fmt.Errorf("%s is not a directory pao may write in: it is a link or a file", p)
		}
	}
	return nil
}

// writeAtomic replaces p with b, by a file written beside it and renamed.
func writeAtomic(p string, b []byte, mode fs.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(p), "."+filepath.Base(p)+".*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }()
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Chmod(mode); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}
