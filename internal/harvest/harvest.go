// Package harvest is the small shared store an agent's outputs are
// written to when it is killed (ADR-0006 point 4). A harvest is a copy of the
// agent's workdir plus a manifest, kept until the operator deletes it: it is
// the place work survives teardown, so nothing expires on its own.
//
// Reading is access-scoped (ADR-0005): a slice is the harvest of one agent, and
// the Authorizer decides who may read it. A denied read looks exactly like a
// harvest that does not exist.
package harvest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
)

// Limits on one harvest. A workdir over them is harvested as far as it fits
// and the manifest says it is incomplete, so the caller can keep the workdir
// instead of destroying work that was not captured.
const (
	MaxFiles = 20000
	MaxBytes = 256 << 20
	// maxSkipped bounds how many skipped paths a manifest lists by name.
	maxSkipped = 200
)

// ErrNotFound is returned for a harvest that does not exist or that the
// requester may not read. The two are deliberately indistinguishable.
var ErrNotFound = errors.New("harvest not found")

var idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// File is one harvested file.
type File struct {
	// Path is slash-separated and relative to the harvested workdir.
	Path string `json:"path"`
	Size int64  `json:"size"`
	// Added is when the operator added the file, nil for one the run left.
	Added *time.Time `json:"added,omitempty"`
}

// Skip is a path that was not copied, and why.
type Skip struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// UnmarshalJSON keeps historical provenance out of the retired API field.
func (m *Manifest) UnmarshalJSON(data []byte) error {
	type fields Manifest
	var wire struct {
		fields
		Origin string `json:"recipe"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	*m = Manifest(wire.fields)
	if m.LegacyOrigin == "" {
		m.LegacyOrigin = wire.Origin
	}
	return nil
}

// Manifest describes one harvest.
type Manifest struct {
	ID    string `json:"id"`
	Agent string `json:"agent"`
	User  string `json:"user,omitempty"` // Agent owner at collection, empty for older harvests.
	// Profile is the profile. Migration may also set it on older runs.
	Profile string `json:"profile,omitempty"`
	// LegacyOrigin preserves the original provenance of historical manifests.
	LegacyOrigin string `json:"legacy_origin,omitempty"`
	// Seed is the harvest the agent's working directory was made from, and
	// Fresh says it was made fresh, from its profile's source. With neither,
	// what it was made from was not recorded.
	Seed  string `json:"seed,omitempty"`
	Fresh bool   `json:"fresh,omitempty"`
	// Checkout is the ref a fresh workdir checked out in place of its
	// profile's, as a review checks out a pull request's head; empty for none.
	Checkout string   `json:"checkout,omitempty"`
	Tags     []string `json:"tags"`
	// Label is the operator's name for the harvest, empty for none. Its id
	// stays what seeds and lineages name it by.
	Label string `json:"label,omitempty"`
	// Requester is who asked for the kill that caused the harvest.
	Requester string    `json:"requester"`
	Time      time.Time `json:"time"`
	// Complete is false when a limit stopped the copy: some regular files were
	// not captured, and the workdir must not be destroyed on this harvest alone.
	Complete bool   `json:"complete"`
	Files    []File `json:"files"`
	Bytes    int64  `json:"bytes"`
	// Skipped lists paths not copied (symbolic links, special files, files over
	// a limit), up to a bound; SkippedTotal counts all of them.
	Skipped      []Skip `json:"skipped,omitempty"`
	SkippedTotal int    `json:"skipped_total,omitempty"`
	// Changes are what the operator changed in it since the run, oldest
	// first, so what the run left stays told apart from them.
	Changes []Change `json:"changes,omitempty"`
	// Transcript is the size in bytes of the backend's transcript of the
	// run, kept beside the files for audit; nil where none was kept.
	Transcript *int64 `json:"transcript,omitempty"`
}

// The kinds of a change to a harvest.
const (
	ChangeAdd    = "add"
	ChangeDelete = "delete"
	ChangeLabel  = "label"
)

// Change is one change the operator made to a harvest.
type Change struct {
	Time time.Time `json:"time"`
	By   string    `json:"by"`
	// Op is ChangeAdd, ChangeDelete or ChangeLabel.
	Op string `json:"op"`
	// Path is the file added or deleted; Label is the label set, empty for
	// one taken away.
	Path  string `json:"path,omitempty"`
	Label string `json:"label,omitempty"`
}

// Curated reports whether the operator added or deleted a file since the run,
// so its files are no longer only what the run left.
func (m Manifest) Curated() bool {
	return slices.ContainsFunc(m.Changes, func(c Change) bool { return c.Op != ChangeLabel })
}

// Summary is the text a kill reports to whoever asked for it.
func (m Manifest) Summary() string {
	var b strings.Builder
	fmt.Fprintf(&b, "harvested %d file(s), %d bytes, from %q as %s", len(m.Files), m.Bytes, m.Agent, m.ID)
	const show = 20
	for i, f := range m.Files {
		if i == show {
			fmt.Fprintf(&b, "\n  ... and %d more", len(m.Files)-show)
			break
		}
		fmt.Fprintf(&b, "\n  %s (%d bytes)", f.Path, f.Size)
	}
	if !m.Complete {
		b.WriteString("\nINCOMPLETE: a limit stopped the copy, so the workdir was kept")
	}
	if m.SkippedTotal > 0 {
		fmt.Fprintf(&b, "\n%d path(s) not copied (links or special files)", m.SkippedTotal)
	}
	return b.String()
}

// Store is the harvest store rooted at one directory.
type Store struct {
	// mu keeps deletion from racing readers of a harvest.
	mu       sync.RWMutex
	root     string
	auth     access.Authorizer
	now      func() time.Time
	maxFiles int
	maxBytes int64
}

// Option tunes a Store.
type Option func(*Store)

// WithClock replaces the clock used to stamp harvests.
func WithClock(now func() time.Time) Option { return func(s *Store) { s.now = now } }

// WithLimits replaces MaxFiles and MaxBytes.
func WithLimits(files int, bytes int64) Option {
	return func(s *Store) { s.maxFiles, s.maxBytes = files, bytes }
}

// New returns a Store under root. A nil Authorizer means operator-only.
func New(root string, a access.Authorizer, opts ...Option) *Store {
	s := &Store{root: root, auth: a, now: time.Now, maxFiles: MaxFiles, maxBytes: MaxBytes}
	for _, o := range opts {
		o(s)
	}
	return s
}

// Origin is what an agent's workdir was made from: the harvest Seed, or, when
// Fresh, its profile's source. Neither is not known.
type Origin struct {
	Seed  string
	Fresh bool
	// Checkout is the ref a fresh workdir checked out; empty for its
	// profile's own.
	Checkout string
	User     string // Agent owner at collection.
}

// Harvest copies the files under workdir into a new harvest of agent, spawned
// from profile with its workdir made from origin, and returns its manifest. The copy is staged and renamed into place, so a
// harvest that fails or is interrupted is never listed. Symbolic links and
// special files are not followed or copied. The directory is best read once
// the agent has stopped writing.
func (s *Store) Harvest(ctx context.Context, agent, profile string, origin Origin, tags []string, workdir string, requester access.Subject) (Manifest, error) {
	if !idPattern.MatchString(agent) {
		return Manifest{}, fmt.Errorf("harvest: bad agent name %q", agent)
	}
	if err := os.MkdirAll(s.root, 0o700); err != nil {
		return Manifest{}, err
	}
	now := s.now().UTC()
	id, err := newID(agent, now)
	if err != nil {
		return Manifest{}, err
	}
	m := Manifest{
		ID: id, User: origin.User, Agent: agent, Profile: profile, Seed: origin.Seed, Fresh: origin.Fresh && origin.Seed == "", Checkout: origin.Checkout, Tags: slices.Clone(tags), Requester: requesterName(requester),
		Time: now, Complete: true, Files: []File{},
	}

	stage := filepath.Join(s.root, ".partial-"+id)
	if err := os.Mkdir(stage, 0o700); err != nil {
		return Manifest{}, err
	}
	fail := func(err error) (Manifest, error) {
		_ = os.RemoveAll(stage)
		return Manifest{}, err
	}
	files := filepath.Join(stage, "files")
	if err := os.Mkdir(files, 0o700); err != nil {
		return fail(err)
	}
	if err := s.copyTree(ctx, workdir, files, &m); err != nil {
		return fail(err)
	}
	if err := writeManifest(filepath.Join(stage, "manifest.json"), m); err != nil {
		return fail(err)
	}
	if err := os.Rename(stage, filepath.Join(s.root, id)); err != nil {
		return fail(err)
	}
	return m, nil
}

func requesterName(s access.Subject) string {
	switch s.Kind {
	case access.KindOperator:
		return "operator"
	case access.KindAgent:
		return "agent:" + s.Name
	default:
		return "unknown"
	}
}

func newID(agent string, now time.Time) (string, error) {
	var b [3]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return agent + "-" + now.Format("20060102t150405z") + "-" + hex.EncodeToString(b[:]), nil
}

func (s *Store) copyTree(ctx context.Context, src, dst string, m *Manifest) error {
	skip := func(rel, reason string) {
		m.SkippedTotal++
		if len(m.Skipped) < maxSkipped {
			m.Skipped = append(m.Skipped, Skip{Path: rel, Reason: reason})
		}
	}
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		slash := filepath.ToSlash(rel)
		target := filepath.Join(dst, rel)

		switch {
		case d.IsDir():
			return os.Mkdir(target, 0o700)
		case d.Type()&fs.ModeSymlink != 0:
			skip(slash, "symlink")
			return nil
		case !d.Type().IsRegular():
			skip(slash, "not a regular file")
			return nil
		}

		info, err := d.Info()
		if err != nil {
			return err
		}
		if len(m.Files) >= s.maxFiles || m.Bytes+info.Size() > s.maxBytes {
			m.Complete = false
			skip(slash, "over limit")
			return nil
		}
		n, _, err := copyFile(p, target, info)
		if err != nil {
			return fmt.Errorf("harvest %s: %w", slash, err)
		}
		m.Files = append(m.Files, File{Path: slash, Size: n})
		m.Bytes += n
		return nil
	})
}

// copyFile copies at most the size the file had when it was listed.
func copyFile(src, dst string, info fs.FileInfo) (n int64, created bool, err error) {
	in, err := os.Open(src)
	if err != nil {
		return 0, false, err
	}
	defer func() { _ = in.Close() }()

	mode := fs.FileMode(0o600)
	if info.Mode()&0o100 != 0 {
		mode = 0o700
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return 0, false, err
	}
	n, err = io.Copy(out, io.LimitReader(in, info.Size()))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return n, true, err
}

func writeManifest(path string, m Manifest) error {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

func (s *Store) load(id string) (Manifest, error) {
	if !idPattern.MatchString(id) {
		return Manifest{}, ErrNotFound
	}
	data, err := os.ReadFile(filepath.Join(s.root, id, "manifest.json"))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return Manifest{}, ErrNotFound
		}
		return Manifest{}, err
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return Manifest{}, fmt.Errorf("harvest %s: manifest: %w", id, err)
	}
	if m.ID != id {
		return Manifest{}, fmt.Errorf("harvest %s: manifest names %q", id, m.ID)
	}
	return m, nil
}

func (s *Store) allowed(who access.Subject, m Manifest) bool {
	// Names can be reused after a kill. Use the owner at collection time
	// and check current holdings even after the registration is gone.
	if who.Kind == access.KindPerson {
		return m.User != "" && who.Name == m.User && len(access.VisibleTags(s.auth, who, m.Tags)) > 0
	}
	// A harvest that carries no tags, as one a restart left of an agent pao
	// had no record of, is the operator's alone to read (ADR-0084): no grant
	// names it by a tag, so a grant would never reach it.
	if len(m.Tags) == 0 && who.Kind == access.KindOperator {
		return true
	}
	return access.Allowed(s.auth, who, access.ReadHarvest, access.AgentResource(m.Agent, m.Tags))
}

// Get returns a harvest's manifest if who may read it.
func (s *Store) Get(who access.Subject, id string) (Manifest, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.get(who, id)
}

func (s *Store) get(who access.Subject, id string) (Manifest, error) {
	m, err := s.load(id)
	if err != nil {
		return Manifest{}, err
	}
	if !s.allowed(who, m) {
		return Manifest{}, ErrNotFound
	}
	return m, nil
}

// List returns the manifests who may read, newest first. A harvest who may
// not read is left out, as if it were not there.
func (s *Store) List(who access.Subject) ([]Manifest, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	entries, err := os.ReadDir(s.root)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var out []Manifest
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		m, err := s.load(e.Name())
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if s.allowed(who, m) {
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Time.Equal(out[j].Time) {
			return out[i].Time.After(out[j].Time)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// InLineage gives an indexed profile precedence over historical provenance.
// Only runs predating recorded origins use the generated-name rule (ADR-0089).
// A historical name alone cannot establish a profile mapping.
func (m Manifest) InLineage(profile string) bool {
	return profile != "" && (m.Profile == profile ||
		(m.Profile == "" && m.LegacyOrigin == "" && GeneratedFrom(m.Agent, profile)))
}

// Lineage returns the harvests of agents spawned from profile that who may
// read, newest first (ADR-0089): those that record the profile, and those from
// before harvests recorded one whose agent has a name generated from it.
func (s *Store) Lineage(who access.Subject, profile string) ([]Manifest, error) {
	all, err := s.List(who)
	if err != nil {
		return nil, err
	}
	var out []Manifest
	for _, m := range all {
		if m.InLineage(profile) {
			out = append(out, m)
		}
	}
	return out, nil
}

// GeneratedFrom reports whether agent is a name pao generates for an agent
// spawned from profile: the profile's name, a dash and six hex digits.
func GeneratedFrom(agent, profile string) bool {
	rest, ok := strings.CutPrefix(agent, profile+"-")
	return ok && generatedSuffix.MatchString(rest)
}

var generatedSuffix = regexp.MustCompile(`^[0-9a-f]{6}$`)

// Read returns one harvested file if who may read the harvest. Only a path the
// manifest lists can be read, so a path cannot reach outside the harvest.
func (s *Store) Read(who access.Subject, id, path string) ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m, err := s.get(who, id)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(m.Files, func(f File) bool { return f.Path == path }) {
		return nil, ErrNotFound
	}
	return os.ReadFile(filepath.Join(s.root, id, "files", filepath.FromSlash(path)))
}

// Restore copies a harvest's files into dst, an empty directory, if who may
// read the harvest, and returns its manifest (ADR-0089). Each file keeps the
// mode it was harvested with, and directories missing on the way are made.
// Nothing outside dst is written: a path the manifest lists that is not local
// is refused, and dst is written through a root opened on it.
func (s *Store) Restore(who access.Subject, id, dst string) (Manifest, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m, err := s.get(who, id)
	if err != nil {
		return Manifest{}, err
	}
	root, err := os.OpenRoot(dst)
	if err != nil {
		return Manifest{}, err
	}
	defer func() { _ = root.Close() }()
	from := filepath.Join(s.root, id, "files")
	for _, f := range m.Files {
		rel := filepath.FromSlash(f.Path)
		if !filepath.IsLocal(rel) {
			return Manifest{}, fmt.Errorf("harvest %s: path %q is not inside it", id, f.Path)
		}
		if err := restoreFile(root, filepath.Join(from, rel), rel); err != nil {
			return Manifest{}, fmt.Errorf("harvest %s: restore %s: %w", id, f.Path, err)
		}
	}
	return m, nil
}

// restoreFile copies the harvested file src to rel under root, as a new file
// with src's mode.
func restoreFile(root *os.Root, src, rel string) error {
	if fi, err := os.Lstat(src); err != nil {
		return err
	} else if !fi.Mode().IsRegular() {
		return errors.New("not a regular file")
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("not a regular file")
	}
	if dir := filepath.Dir(rel); dir != "." {
		if err := root.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	out, err := root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

// Delete removes a harvest. Only the operator may: a harvest is the record that
// work survived, and deleting it is as deliberate as the kill that made it.
func (s *Store) Delete(who access.Subject, id string) error {
	if who.Kind != access.KindOperator {
		return ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.load(id); err != nil {
		return err
	}
	return os.RemoveAll(filepath.Join(s.root, id))
}

// transcriptFile is the name a retained transcript has inside its harvest,
// next to files/ and not in it, so it is never restored or seeded into a
// workdir.
const transcriptFile = "transcript"

// Retain copies the regular file src, a run's transcript, into harvest id for
// audit and records its size in the manifest. A src that is missing or is not
// a regular file is an error: the caller says what was not kept.
func (s *Store) Retain(id, src string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.load(id)
	if err != nil {
		return err
	}
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("transcript %s is not a regular file", src)
	}
	dst := filepath.Join(s.root, id, transcriptFile)
	n, created, err := copyFile(src, dst, info)
	if err != nil {
		if created {
			// Only a partial file this call made; one already kept stays.
			_ = os.Remove(dst)
		}
		return err
	}
	m.Transcript = &n
	return writeManifest(filepath.Join(s.root, id, "manifest.json"), m)
}

// ReadTranscript returns the transcript kept with harvest id if who may read
// the harvest; ErrNotFound where none was kept.
func (s *Store) ReadTranscript(who access.Subject, id string) ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m, err := s.get(who, id)
	if err != nil {
		return nil, err
	}
	if m.Transcript == nil {
		return nil, ErrNotFound
	}
	return os.ReadFile(filepath.Join(s.root, id, transcriptFile))
}
