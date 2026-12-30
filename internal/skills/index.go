// Package skills reads a skills source: a directory of skill files with an
// index at its root naming each one (ADR-0070 point 1).
package skills

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v3"
)

// IndexFile is the index's name, at the root of a source.
const IndexFile = "index.yaml"

// Bounds on what a source may hold.
const (
	// MaxIndex is the largest index read.
	MaxIndex = 1 << 20
	// MaxFile is the largest skill file.
	MaxFile = 256 << 10
	// MaxDescription is the longest description, in bytes.
	MaxDescription = 300
	// MaxSkills is the most skills one index may list.
	MaxSkills = 500
)

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// ValidName reports whether name may name a skill: lowercase letters, digits
// and hyphens, starting with a letter or digit.
func ValidName(name string) bool { return namePattern.MatchString(name) }

// Skill is one entry of an index.
type Skill struct {
	// Name is how a tag names the skill.
	Name string `yaml:"name"`
	// File is the skill's file, relative to the source.
	File   string `yaml:"file"`
	Folder string `yaml:"folder,omitempty"`
	// Description says what the skill is for and when to read it.
	Description string `yaml:"description"`
}

// Index is a source's index, checked whole.
type Index struct {
	// Dir is the source.
	Dir    string
	skills map[string]Skill
}

// Get is the skill named name.
func (x Index) Get(name string) (Skill, bool) {
	s, ok := x.skills[name]
	return s, ok
}

// Skills are the index's skills, in order of name.
func (x Index) Skills() []Skill {
	out := make([]Skill, 0, len(x.skills))
	for _, n := range slices.Sorted(maps.Keys(x.skills)) {
		out = append(out, x.skills[n])
	}
	return out
}

// Path is where a skill's file is.
func (x Index) Path(s Skill) string { return filepath.Join(x.Dir, filepath.FromSlash(s.File)) }

// Load reads and checks the index of the source at dir. An index that breaks
// any rule is refused whole.
func Load(dir string) (Index, error) {
	if !filepath.IsAbs(dir) {
		return Index{}, fmt.Errorf("skills source %q must be an absolute path", dir)
	}
	if err := isDir(dir); err != nil {
		return Index{}, fmt.Errorf("skills source %s: %w", dir, err)
	}
	b, err := readRegular(filepath.Join(dir, IndexFile), MaxIndex)
	if err != nil {
		return Index{}, fmt.Errorf("skills source %s: %w", dir, err)
	}
	var doc struct {
		Skills []Skill `yaml:"skills"`
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&doc); err != nil && !errors.Is(err, io.EOF) {
		return Index{}, fmt.Errorf("skills source %s: %s: %w", dir, IndexFile, err)
	}
	if len(doc.Skills) > MaxSkills {
		return Index{}, fmt.Errorf("skills source %s: %s lists %d skills, more than %d", dir, IndexFile, len(doc.Skills), MaxSkills)
	}
	x := Index{Dir: dir, skills: make(map[string]Skill, len(doc.Skills))}
	for i, s := range doc.Skills {
		at := fmt.Sprintf("skills source %s: %s: skills[%d]", dir, IndexFile, i)
		if err := check(s); err != nil {
			return Index{}, fmt.Errorf("%s: %w", at, err)
		}
		if _, ok := x.skills[s.Name]; ok {
			return Index{}, fmt.Errorf("%s: name %q is listed twice", at, s.Name)
		}
		if err := isFileIn(dir, s.File); err != nil {
			return Index{}, fmt.Errorf("%s (%s): %w", at, s.Name, err)
		}
		if s.Folder != "" {
			if !fs.ValidPath(s.Folder) || s.Folder == "." || strings.Contains(s.Folder, "\\") {
				return Index{}, fmt.Errorf("%s: folder %q must be inside the source", at, s.Folder)
			}
			p := dir
			for part := range strings.SplitSeq(s.Folder, "/") {
				p = filepath.Join(p, part)
				if err := isDir(p); err != nil {
					return Index{}, fmt.Errorf("%s (%s): folder %q: %w", at, s.Name, s.Folder, err)
				}
			}
		}
		x.skills[s.Name] = s
	}
	return x, nil
}

func check(s Skill) error {
	switch {
	case !ValidName(s.Name):
		return fmt.Errorf("name %q must be lowercase letters, digits and hyphens, at most 64", s.Name)
	case !filepath.IsLocal(filepath.FromSlash(s.File)) || strings.Contains(s.File, `\`):
		return fmt.Errorf("file %q must be a path inside the source", s.File)
	case strings.TrimSpace(s.Description) == "":
		return errors.New("description is required: what the skill is for and when to read it")
	case len(s.Description) > MaxDescription:
		return fmt.Errorf("description is longer than %d bytes", MaxDescription)
	case strings.Contains(s.Description, "<!--") || strings.Contains(s.Description, "-->"):
		return errors.New("description may not hold <!-- or -->")
	}
	for _, r := range s.Description {
		if unicode.IsControl(r) {
			return errors.New("description must be one line of plain text")
		}
	}
	return nil
}

// isFileIn checks that rel names a regular file inside dir, with no link on
// the way to it.
func isFileIn(dir, rel string) error {
	p := dir
	parts := strings.Split(filepath.FromSlash(rel), string(filepath.Separator))
	for i, part := range parts {
		p = filepath.Join(p, part)
		fi, err := os.Lstat(p)
		if err != nil {
			return fmt.Errorf("file %q: %w", rel, err)
		}
		switch last := i == len(parts)-1; {
		case fi.Mode()&fs.ModeSymlink != 0:
			return fmt.Errorf("file %q: %s is a link", rel, p)
		case last && !fi.Mode().IsRegular():
			return fmt.Errorf("file %q is not a regular file", rel)
		case last && fi.Size() > MaxFile:
			return fmt.Errorf("file %q is larger than %d bytes", rel, MaxFile)
		}
	}
	return nil
}

func isDir(p string) error {
	fi, err := os.Lstat(p)
	switch {
	case err != nil:
		return err
	case fi.Mode()&fs.ModeSymlink != 0:
		return errors.New("is a link")
	case !fi.IsDir():
		return errors.New("is not a directory")
	}
	return nil
}

// readRegular reads p, a regular file and not a link, of at most max bytes.
func readRegular(p string, max int64) ([]byte, error) {
	fi, err := os.Lstat(p)
	switch {
	case err != nil:
		return nil, err
	case !fi.Mode().IsRegular():
		return nil, fmt.Errorf("%s is not a regular file", filepath.Base(p))
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, fmt.Errorf("%s is larger than %d bytes", filepath.Base(p), max)
	}
	return b, nil
}

// Resolve looks each name up in layers, in order, and takes it from the first
// that has it (ADR-0070 point 2): a user's source over the node's. Names in no
// layer are missing.
func Resolve(names []string, layers ...Index) (ds []Delivery, missing []string) {
	for _, n := range names {
		found := false
		for _, x := range layers {
			if s, ok := x.Get(n); ok {
				d := Delivery{Skill: s, From: x.Path(s)}
				if s.Folder != "" {
					d.Folder = filepath.Join(x.Dir, s.Folder)
				}
				ds = append(ds, d)
				found = true
				break
			}
		}
		if !found {
			missing = append(missing, n)
		}
	}
	return ds, missing
}
