package config

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/grants"
)

// ErrMoved means the configuration on disk changed between a proposal and its
// application: what was judged is no longer what would be written.
var ErrMoved = errors.New("the configuration changed since the change was proposed; propose it again")

// Change is one mutation of the configuration, not yet made: what a store
// method does, held so it can be proposed, judged and only then applied
// (ADR-0137 point 2). Each constructor names the one surface it changes.
type Change struct {
	profile *profileEdit
	fn      func(*model) error
}

// Proposal is a change applied to a candidate of the configuration and checked
// whole, with nothing written (ADR-0137 point 8). It says what the change does,
// for whoever judges it, and is applied with Store.Apply only while the
// configuration on disk is still the one it was made from.
type Proposal struct {
	// Changes are what the change writes, each with what it replaces: a key
	// of pao.yaml, or a file of the folder. A person's attachment values are
	// shown only as set, never as written.
	Changes []Changed
	// Before is the configuration as it is on disk; After is the candidate.
	Before, After *Config

	profilePath   string
	profileExists bool
	profileBefore string
	overlay       map[string][]byte
	fp            string
	store         *Store
}

// Changed is one part of a change: where, and its text before and after (empty
// for none).
type Changed struct {
	// Where names it: "pao.yaml tags:" or a file of the folder relative to it.
	Where string `json:"where"`
	// Key is the top-level key of pao.yaml it rewrites, empty for a file of
	// the folder.
	Key    string `json:"key,omitempty"`
	Before string `json:"before"`
	After  string `json:"after"`
}

// PaoKeys are the top-level keys of pao.yaml the proposal rewrites, sorted.
func (p *Proposal) PaoKeys() []string {
	var out []string
	for _, c := range p.Changes {
		if c.Key != "" {
			out = append(out, c.Key)
		}
	}
	return out
}

// Tier is the tier the proposal needs (ADR-0137 point 1), with why for
// NodeRoot: ChangeTier of the configuration before and after, and NodeRoot too
// for any rewrite of the gate:, secrets: or mcp_upstreams: key of pao.yaml,
// or of a setting that holds a key in all but name (rootSettings), even one
// whose effect is what the defaults already were.
func (p *Proposal) Tier() (NodeTier, []string) {
	t, why := ChangeTier(p.Before, p.After)
	for _, k := range p.PaoKeys() {
		if w := keyWhy(k); w != "" && !slices.Contains(why, w) {
			t, why = NodeRoot, append(why, w)
		}
	}
	return t, why
}

// keyWhy is why a rewrite of the top-level key k of pao.yaml is a node-root
// change whatever it does, empty for a key whose tier is judged by what the
// change does alone.
func keyWhy(k string) string {
	switch k {
	case KeyGate:
		return "it changes the gate's settings"
	case KeyMCPUpstreams:
		return "it changes the proxied MCP servers"
	case KeySecrets:
		return "it changes the secret entries"
	}
	return rootSettings[k]
}

// Propose applies c to a candidate of the configuration and checks the whole
// candidate as a load would, writing nothing. It is nil, with no error, when the
// change is already so. A change that does not load is refused here, so a
// refusal never leaves anything written.
func (s *Store) Propose(c Change) (*Proposal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c.profile != nil {
		return s.proposeProfile(c.profile)
	}
	if c.fn == nil {
		return nil, errors.New("an empty change")
	}
	p, err := s.prepare(c.fn)
	if err != nil || p == nil {
		return nil, err
	}
	if p.Before, err = s.ld.load(s.path, nil); err != nil {
		return nil, fmt.Errorf("the configuration on disk does not load, so no change is judged against it: %w", err)
	}
	if p.Changes, err = s.describe(p.overlay); err != nil {
		return nil, err
	}
	return p, nil
}

// Files are the files the proposal writes or removes, sorted.
func (p *Proposal) Files() []string { return slices.Sorted(maps.Keys(p.overlay)) }

// Guarded are the files whose git working trees a write checks and holds:
// those it writes, and pao.yaml when the configuration folder is git-sourced,
// even when the change writes nothing there (a profile in a profiles_dir
// outside the folder), since a folder pinned by a rollback is refused for
// any change (ADR-0140 point 3).
func (p *Proposal) Guarded() []string {
	files := p.Files()
	if p.store.GitSourced() && !slices.Contains(files, p.store.path) {
		files = append(files, p.store.path)
		slices.Sort(files)
	}
	return files
}

// GitSourced also covers a profiles_dir outside the configuration folder.
func (p *Proposal) GitSourced() bool {
	return p.store.GitSourced() || (p.profilePath != "" && InGitTree(filepath.Dir(p.profilePath)))
}

// Apply writes a proposal, only if the configuration on disk is still the one
// it was made from, and checks it whole again first. It then swaps it in when
// it can be taken without a restart, as every store method does.
func (s *Store) Apply(p *Proposal) (Result, error) {
	if p == nil || p.store != s {
		return Result{}, errors.New("not a proposal of this store")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	fp, err := s.fingerprint()
	if err != nil {
		return Result{}, err
	}
	if fp != p.fp {
		return Result{}, ErrMoved
	}
	if p.profilePath != "" {
		old, exists, err := profileContents(p.profilePath)
		if err != nil {
			return Result{}, err
		}
		if exists != p.profileExists || old != p.profileBefore {
			return Result{}, ErrMoved
		}
	}
	cfg, err := s.check(p.overlay)
	if err != nil {
		return Result{}, err
	}
	p.After = cfg
	return s.write(p)
}

// fingerprint is a digest of every file the store reads and writes: pao.yaml,
// access.yaml and each file under people/.
func (s *Store) fingerprint() (string, error) {
	root := filepath.Dir(s.path)
	h := sha256.New()
	add := func(path string) error {
		b, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			_, _ = fmt.Fprintf(h, "%s\x00-\x00", path)
			return nil
		}
		if err != nil {
			return err
		}
		_, _ = fmt.Fprintf(h, "%s\x00%d\x00", path, len(b))
		h.Write(b)
		return nil
	}
	if err := add(s.path); err != nil {
		return "", err
	}
	if err := add(filepath.Join(root, AccessFile)); err != nil {
		return "", err
	}
	files, err := (source{root: root}).triggerFiles()
	if err != nil {
		return "", err
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if err := add(filepath.Join(root, "triggers", name+".yaml")); err != nil {
			return "", err
		}
	}
	err = filepath.WalkDir(filepath.Join(root, PeopleDir), func(path string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil || d.IsDir() {
			return err
		}
		return add(path)
	})
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// describe is what an overlay changes: each changed key of pao.yaml, and each
// file of the folder with its content before and after.
func (s *Store) describe(overlay map[string][]byte) ([]Changed, error) {
	root := filepath.Dir(s.path)
	var out []Changed
	for _, path := range slices.Sorted(maps.Keys(overlay)) {
		was, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		if path == s.path {
			ks, err := changedKeys(was, overlay[path])
			if err != nil {
				return nil, err
			}
			out = append(out, ks...)
			continue
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			rel = path
		}
		c := Changed{Where: filepath.ToSlash(rel), Before: string(was), After: string(overlay[path])}
		if filepath.Base(path) == indexFile {
			c.Before, c.After = redactIndex(was), redactIndex(overlay[path])
		}
		out = append(out, c)
	}
	return out, nil
}

// attachmentSet stands for an attachment's value where a change is shown.
const attachmentSet = "(set)"

// redactIndex is a person's index.yaml with each attachment's value shown only
// as set (ADR-0137 point 6).
func redactIndex(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	var p Person
	if err := decodeStrict(indexFile, b, &p); err != nil {
		return "(a file that does not read)"
	}
	for k, v := range p.Attachments {
		if v != "" {
			p.Attachments[k] = attachmentSet
		}
	}
	out, err := encodeFile(p)
	if err != nil {
		return "(a file that does not read)"
	}
	return string(out)
}

// GitSourced reports whether the configuration folder is inside a git working
// tree (ADR-0135), where an agent's change is committed and pushed once
// written (ADR-0140).
func (s *Store) GitSourced() bool { return InGitTree(filepath.Dir(s.path)) }

// InGitTree reports whether dir is inside a git working tree: it, or a
// directory above it, holds .git. Like git, it looks no higher than a
// directory GIT_CEILING_DIRECTORIES names.
func InGitTree(dir string) bool {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	ceilings := map[string]bool{}
	for _, c := range filepath.SplitList(os.Getenv("GIT_CEILING_DIRECTORIES")) {
		if filepath.IsAbs(c) {
			ceilings[filepath.Clean(c)] = true
		}
	}
	for {
		if _, err := os.Lstat(filepath.Join(abs, ".git")); err == nil {
			return true
		}
		up := filepath.Dir(abs)
		if up == abs || ceilings[up] {
			return false
		}
		abs = up
	}
}

// TagChange sets the tag name's bundle under tags: in pao.yaml to def, or
// removes the tag when def is nil (ADR-0137 point 8).
func TagChange(name string, def any) Change {
	return Change{fn: func(m *model) error {
		if err := CheckTagName(name); err != nil {
			return err
		}
		return m.rewrite(KeyTags, nil, name, def, false)
	}}
}

// DangerGroupChange sets the node's danger group name under gate: groups: in
// pao.yaml to def, or removes it when def is nil.
func DangerGroupChange(name string, def any) Change {
	return Change{fn: func(m *model) error {
		if name == "" || strings.Contains(name, "/") {
			return fmt.Errorf("a node's danger group %q needs a name with no '/'", name)
		}
		return m.rewrite(KeyGate, []string{"groups"}, name, def, false)
	}}
}

// GateSettingChange sets one setting of gate: in pao.yaml to v, or removes it
// when v is nil.
func GateSettingChange(key string, v any) Change {
	return Change{fn: func(m *model) error {
		if key == "" {
			return errors.New("a gate setting needs a name")
		}
		return m.rewrite(KeyGate, nil, key, v, false)
	}}
}

// SecretChange sets the secret entry name under secrets: in pao.yaml to def,
// whose name: must be name, or removes it when def is nil. An entry says where
// the value is read from and where it goes, never the value (ADR-0137 point 6).
func SecretChange(name string, def any) Change {
	return Change{fn: func(m *model) error {
		if name == "" {
			return errors.New("a secret needs a name")
		}
		// Replacing a marked entry could transfer the operator's mark to a
		// different credential without touching mcp_bindable itself.
		var o Orchestrator
		if err := decodeStrict("pao.yaml", m.current(), &o); err != nil {
			return err
		}
		if slices.Contains(o.MCPBindable.Secrets, name) {
			return fmt.Errorf("secret %q is marked bindable to MCP servers; only the operator may change it", name)
		}
		return m.rewrite(KeySecrets, nil, name, def, true)
	}}
}

// PersonChange edits the person name with fn.
func PersonChange(name string, fn func(*Person) error) Change {
	return Change{fn: func(m *model) error {
		p, err := m.person(name)
		if err != nil {
			return err
		}
		return fn(p)
	}}
}

// AddPersonChange makes a person: a directory with an index.
func AddPersonChange(name string, operator bool) Change {
	return Change{fn: func(m *model) error {
		if _, ok := m.people[name]; ok {
			return fmt.Errorf("%w: %q", ErrPersonExists, name)
		}
		m.people[name] = &Person{Name: name, Operator: operator}
		return nil
	}}
}

// AccountsChange rewrites the accounts: key of pao.yaml with fn.
func AccountsChange(fn func([]Account) ([]Account, error)) Change {
	return Change{fn: func(m *model) error {
		as, err := accountsIn(m.current())
		if err != nil {
			return fmt.Errorf("pao.yaml: %w", err)
		}
		if as, err = fn(as); err != nil {
			return err
		}
		m.pao, err = withAccounts(m.current(), as)
		return err
	}}
}

// GrantsChange rewrites access.yaml's grants with fn.
func GrantsChange(fn func([]grants.Entry) ([]grants.Entry, error)) Change {
	return Change{fn: func(m *model) error {
		gs, err := fn(slices.Clone(m.grants))
		if err != nil {
			return err
		}
		m.grants = gs
		return nil
	}}
}

// current is pao.yaml as the mutation has it so far.
func (m *model) current() []byte {
	if m.pao != nil {
		return m.pao
	}
	return m.paoBefore
}

// rewrite sets one entry of a key of pao.yaml in the candidate.
func (m *model) rewrite(key string, path []string, name string, def any, list bool) error {
	b, err := withEntry(m.current(), key, path, name, def, list)
	if err != nil {
		return err
	}
	// pao.yaml is written again only when a key's value changes: a change
	// already so leaves the file, its formatting included, as it is.
	ks, err := changedKeys(m.paoBefore, b)
	if err != nil {
		return err
	}
	if len(ks) == 0 {
		m.pao = nil
		return nil
	}
	m.pao = b
	return nil
}

// SetTag sets a tag's bundle in pao.yaml; only the tags: key is rewritten.
func (s *Store) SetTag(name string, def any) (Result, error) {
	return s.change(TagChange(name, nonNil(def)).fn)
}

// RemoveTag takes a tag from pao.yaml.
func (s *Store) RemoveTag(name string) (Result, error) {
	return s.change(TagChange(name, nil).fn)
}

// SetDangerGroup sets a node's danger group in pao.yaml; only the gate: key is
// rewritten.
func (s *Store) SetDangerGroup(name string, def any) (Result, error) {
	return s.change(DangerGroupChange(name, nonNil(def)).fn)
}

// RemoveDangerGroup takes a node's danger group from pao.yaml.
func (s *Store) RemoveDangerGroup(name string) (Result, error) {
	return s.change(DangerGroupChange(name, nil).fn)
}

// SetGateSetting sets one setting of gate: in pao.yaml; nil removes it.
func (s *Store) SetGateSetting(key string, v any) (Result, error) {
	return s.change(GateSettingChange(key, v).fn)
}

// SetSecret adds a secret entry to pao.yaml, or replaces the one of that name;
// only the secrets: key is rewritten.
func (s *Store) SetSecret(name string, def any) (Result, error) {
	return s.change(SecretChange(name, nonNil(def)).fn)
}

// RemoveSecret takes a secret entry from pao.yaml.
func (s *Store) RemoveSecret(name string) (Result, error) {
	return s.change(SecretChange(name, nil).fn)
}

// nonNil is def, or an empty mapping for nil, so a set never removes.
func nonNil(def any) any {
	if def == nil {
		return map[string]any{}
	}
	return def
}
