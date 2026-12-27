package config

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/grants"
)

var (
	// ErrNotOnFolder means the node has not adopted the configuration folder: no
	// people/ directory is beside pao.yaml. The import makes one.
	ErrNotOnFolder = errors.New("the node is not on the configuration folder layout; the import at start adopts it")
	// ErrNoPerson means a change names a person who has no directory.
	ErrNoPerson = errors.New("no such person")
	// ErrPersonExists means a person already has that directory.
	ErrPersonExists = errors.New("person already exists")
)

// Store is the one writer of the configuration folder. Every change made in the
// management UI or from chat is a method on it, and each is one mutation: it is
// applied to a candidate of the folder, the candidate is checked as a load checks
// it, whole, and only if it passes is the one file it names written. pao never
// holds configuration that is not on disk and never writes a file it would
// refuse. Safe for concurrent use; one writer at a time.
type Store struct {
	// Unapplied lists reloadable settings the running node builds only at startup.
	Unapplied []string
	// CheckCandidate runs adapter checks with the same file overlay as the load.
	CheckCandidate func(Loader, *Config) error
	path           string
	ld             Loader
	live           *Live
	checks         []func(*Config) error
	mu             sync.Mutex
}

// NewStore is the store of the configuration whose pao.yaml is at path. live,
// when not nil, is the configuration in effect, which a written change replaces
// when it can be taken without a restart. checks are the checks a load does not
// know, such as the channel adapters' own.
func NewStore(path string, ld Loader, live *Live, checks ...func(*Config) error) *Store {
	return &Store{path: path, ld: ld, live: live, checks: checks}
}

// Result says what a change did.
type Result struct {
	// Written are the files written or removed, none when the change was already
	// so.
	Written []string
	// Diff is what the written configuration changes from the one in effect.
	Diff Difference
	// Applied is whether the new configuration is now in effect.
	Applied bool
	// Note says, when it is not applied, why: a difference only a restart takes,
	// or the configuration in effect having moved meanwhile.
	Note string
}

// NoteRestart is said of a change that is on disk and that a restart takes.
const NoteRestart = "written, takes effect at next restart"

// model is a candidate of the folder, which a mutation edits.
type model struct {
	people map[string]*Person
	grants []grants.Entry
	// pao is the new pao.yaml, when the mutation rewrites it.
	pao []byte
	// paoBefore is pao.yaml as it is.
	paoBefore []byte
}

func (m *model) person(name string) (*Person, error) {
	p, ok := m.people[name]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrNoPerson, name)
	}
	return p, nil
}

// change applies fn to a candidate of the folder and writes what it changed,
// once the whole candidate loads.
func (s *Store) change(fn func(*model) error) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.prepare(fn)
	if err != nil || p == nil {
		return Result{}, err
	}
	return s.write(p)
}

// prepare applies fn to a candidate of the folder and checks the whole
// candidate, writing nothing. It is nil when the change is already so. s.mu is
// held.
func (s *Store) prepare(fn func(*model) error) (*Proposal, error) {
	src := source{root: filepath.Dir(s.path)}
	fp, err := s.fingerprint()
	if err != nil {
		return nil, err
	}
	before, on, err := src.readFolder()
	if err != nil {
		return nil, err
	}
	if !on {
		return nil, ErrNotOnFolder
	}
	after, _, err := src.readFolder()
	if err != nil {
		return nil, err
	}
	pao, err := os.ReadFile(s.path)
	if err != nil {
		return nil, err
	}
	m := &model{people: map[string]*Person{}, grants: after.grants, paoBefore: pao}
	for i := range after.people {
		m.people[after.people[i].Name] = &after.people[i]
	}
	if err := fn(m); err != nil {
		return nil, err
	}
	overlay, err := s.diffFiles(src.root, before, m)
	if err != nil {
		return nil, err
	}
	if len(overlay) == 0 {
		return nil, nil
	}
	cfg, err := s.check(overlay)
	if err != nil {
		return nil, err
	}
	return &Proposal{After: cfg, overlay: overlay, fp: fp, store: s}, nil
}

// check loads the configuration with overlay in place of what is on disk and
// runs the checks a load does not know.
func (s *Store) check(overlay map[string][]byte) (*Config, error) {
	ld := s.ld
	ld.overlay = overlay
	cfg, err := ld.load(s.path, nil)
	if err != nil {
		return nil, fmt.Errorf("refused, nothing written: %w", err)
	}
	if s.CheckCandidate != nil {
		if err := s.CheckCandidate(ld, cfg); err != nil {
			return nil, fmt.Errorf("refused, nothing written: %w", err)
		}
	}
	for _, check := range s.checks {
		if err := check(cfg); err != nil {
			return nil, fmt.Errorf("refused, nothing written: %w", err)
		}
	}
	return cfg, nil
}

// write writes a checked candidate and swaps it in when it can be taken
// without a restart. s.mu is held.
func (s *Store) write(p *Proposal) (Result, error) {
	res := Result{}
	for _, path := range slices.Sorted(maps.Keys(p.overlay)) {
		if err := writeOverlay(path, p.overlay[path]); err != nil {
			return res, fmt.Errorf("%s: %w (written so far: %v)", path, err, res.Written)
		}
		res.Written = append(res.Written, path)
	}
	if s.live == nil {
		return res, nil
	}
	cfg := p.After
	cur := s.live.Current()
	res.Diff = Diff(cur, cfg)
	switch {
	case len(res.Diff.RestartOnly) > 0 || slices.ContainsFunc(res.Diff.Reloadable, func(key string) bool { return slices.Contains(s.Unapplied, key) }):
		res.Note = NoteRestart
	case res.Diff.Empty():
		res.Applied = true
	case s.live.Replace(cur, cfg):
		res.Applied = true
	default:
		res.Note = "written; the configuration in effect moved meanwhile, so reload to apply it"
	}
	return res, nil
}

func writeOverlay(path string, b []byte) error {
	if b == nil {
		err := os.Remove(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return writeWhole(path, b)
}

// diffFiles is the files whose content the mutation changed, by path, with the
// content, nil for a removed file. A file the mutation does not change is not in
// it, so a mutation only ever touches the files it names.
func (s *Store) diffFiles(root string, before folder, m *model) (map[string][]byte, error) {
	out := map[string][]byte{}
	was := map[string]Person{}
	for _, p := range before.people {
		was[p.Name] = p
	}
	for _, name := range slices.Sorted(maps.Keys(m.people)) {
		p := *m.people[name]
		old := was[name] // zero for a new person
		for _, k := range personFiles {
			nb, err := p.render(k)
			if err != nil {
				return nil, err
			}
			ob, err := old.render(k)
			if err != nil {
				return nil, err
			}
			// a new person's directory is made by its index
			if _, existed := was[name]; (existed || k != kindIndex) && bytes.Equal(nb, ob) {
				continue
			}
			out[filepath.Join(root, PeopleDir, name, string(k))] = nb
		}
	}
	for name := range was {
		if _, ok := m.people[name]; !ok {
			return nil, fmt.Errorf("%s: a person is removed by hand, not by the store", name)
		}
	}
	na, err := renderAccess(m.grants)
	if err != nil {
		return nil, err
	}
	oa, err := renderAccess(before.grants)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(na, oa) {
		out[filepath.Join(root, AccessFile)] = na
	}
	if m.pao != nil && !bytes.Equal(m.pao, m.paoBefore) {
		out[s.path] = m.pao
	}
	return out, nil
}

// AddPerson makes a person: a directory with an index.
func (s *Store) AddPerson(name string, operator bool) (Result, error) {
	return s.change(func(m *model) error {
		if _, ok := m.people[name]; ok {
			return fmt.Errorf("%w: %q", ErrPersonExists, name)
		}
		m.people[name] = &Person{Name: name, Operator: operator}
		return nil
	})
}

// SetOperator sets whether a person acts as the operator.
func (s *Store) SetOperator(person string, on bool) (Result, error) {
	return s.edit(person, func(p *Person) error { p.Operator = on; return nil })
}

// AddHandle gives a person their handle on a provider. A person has one per
// provider, so changing it is removing it and adding the new one; a handle that
// is another person's is refused when the folder is checked.
func (s *Store) AddHandle(person, provider, id string) (Result, error) {
	return s.edit(person, func(p *Person) error {
		if cur, ok := p.Handles[provider]; ok {
			return fmt.Errorf("%s already has a handle on %s (%s); remove it first", person, provider, cur)
		}
		if p.Handles == nil {
			p.Handles = map[string]string{}
		}
		p.Handles[provider] = id
		return nil
	})
}

// RemoveHandle takes a person's handle on a provider away.
func (s *Store) RemoveHandle(person, provider string) (Result, error) {
	return s.edit(person, func(p *Person) error {
		if _, ok := p.Handles[provider]; !ok {
			return fmt.Errorf("%s has no handle on %s", person, provider)
		}
		delete(p.Handles, provider)
		return nil
	})
}

// SetBaseChannel sets the channel where pao asks about a person's agents; empty
// is their private conversation.
func (s *Store) SetBaseChannel(person, channel string) (Result, error) {
	return s.edit(person, func(p *Person) error { p.BaseChannel = channel; return nil })
}

// SetChannel adds a channel to a person's, or replaces the one of that name. The
// person is its owner.
func (s *Store) SetChannel(person string, c Channel) (Result, error) {
	return s.edit(person, func(p *Person) error {
		c.Owner = person
		if i := slices.IndexFunc(p.Channels, func(x Channel) bool { return x.Name == c.Name }); i >= 0 {
			p.Channels[i] = c
		} else {
			p.Channels = append(p.Channels, c)
		}
		return nil
	})
}

// RemoveChannel takes a channel from a person's.
func (s *Store) RemoveChannel(person, name string) (Result, error) {
	return s.edit(person, func(p *Person) error {
		i := slices.IndexFunc(p.Channels, func(x Channel) bool { return x.Name == name })
		if i < 0 {
			return fmt.Errorf("%s has no channel %q", person, name)
		}
		p.Channels = slices.Delete(p.Channels, i, i+1)
		return nil
	})
}

// Bind adds a standing binding to a person's routes.
func (s *Store) Bind(person string, b Binding) (Result, error) {
	return s.edit(person, func(p *Person) error {
		if slices.ContainsFunc(p.Routes.Bindings, func(x Binding) bool { return x.Key() == b.Key() }) {
			return fmt.Errorf("agent %q is already bound to %s", b.Agent, b.To)
		}
		p.Routes.Bindings = append(p.Routes.Bindings, b)
		return nil
	})
}

// Unbind takes a standing binding from a person's routes.
func (s *Store) Unbind(person string, b Binding) (Result, error) {
	return s.edit(person, func(p *Person) error {
		i := slices.IndexFunc(p.Routes.Bindings, func(x Binding) bool { return x.Key() == b.Key() })
		if i < 0 {
			return fmt.Errorf("agent %q is not bound to %s", b.Agent, b.To)
		}
		p.Routes.Bindings = slices.Delete(p.Routes.Bindings, i, i+1)
		return nil
	})
}

// SetStream keeps an agent's stream binding in its person's routes.
func (s *Store) SetStream(person, agent string, r StreamRoute) (Result, error) {
	return s.edit(person, func(p *Person) error {
		if p.Routes.Streams == nil {
			p.Routes.Streams = map[string]StreamRoute{}
		}
		p.Routes.Streams[agent] = r
		return nil
	})
}

// ClearStream drops an agent's stream binding.
func (s *Store) ClearStream(person, agent string) (Result, error) {
	return s.edit(person, func(p *Person) error { delete(p.Routes.Streams, agent); return nil })
}

// SetDefault makes agent the default agent of a channel, or a group by name.
func (s *Store) SetDefault(person, channel, agent string) (Result, error) {
	return s.edit(person, func(p *Person) error {
		if p.Routes.Defaults == nil {
			p.Routes.Defaults = map[string]string{}
		}
		p.Routes.Defaults[channel] = agent
		return nil
	})
}

// ClearDefault takes a channel's default agent away.
func (s *Store) ClearDefault(person, channel string) (Result, error) {
	return s.edit(person, func(p *Person) error { delete(p.Routes.Defaults, channel); return nil })
}

// Trust remembers an allow in a person's trusted answers. One already there is
// not added twice.
func (s *Store) Trust(person string, r gate.Rule) (Result, error) {
	return s.edit(person, func(p *Person) error {
		if err := r.Check(); err != nil {
			return err
		}
		if !slices.ContainsFunc(p.Trusted, func(x gate.Rule) bool { return sameRule(x, r) }) {
			p.Trusted = append(p.Trusted, r)
		}
		return nil
	})
}

// Distrust forgets a remembered allow.
func (s *Store) Distrust(person string, r gate.Rule) (Result, error) {
	return s.edit(person, func(p *Person) error {
		i := slices.IndexFunc(p.Trusted, func(x gate.Rule) bool { return sameRule(x, r) })
		if i < 0 {
			return errors.New("no such remembered answer")
		}
		p.Trusted = slices.Delete(p.Trusted, i, i+1)
		return nil
	})
}

func sameRule(a, b gate.Rule) bool {
	ma, errA := ruleMap(a)
	mb, errB := ruleMap(b)
	if errA != nil || errB != nil {
		return false
	}
	return fmt.Sprint(ma) == fmt.Sprint(mb)
}

// AddGrant gives a grant in access.yaml. One already given is not added twice.
func (s *Store) AddGrant(g access.Grant) (Result, error) {
	return s.change(func(m *model) error {
		if err := g.Validate(); err != nil {
			return err
		}
		e := grants.EntryOf(g)
		if !slices.Contains(m.grants, e) {
			m.grants = append(m.grants, e)
		}
		return nil
	})
}

// RemoveGrant takes a grant away.
func (s *Store) RemoveGrant(g access.Grant) (Result, error) {
	return s.change(func(m *model) error {
		i := slices.Index(m.grants, grants.EntryOf(g))
		if i < 0 {
			return errors.New("no such grant")
		}
		m.grants = slices.Delete(m.grants, i, i+1)
		return nil
	})
}

// SetAccount adds an account to pao.yaml, or replaces the one of that name. Only
// the accounts: key is rewritten.
func (s *Store) SetAccount(a Account) (Result, error) {
	return s.accounts(func(as []Account) ([]Account, error) {
		if i := slices.IndexFunc(as, func(x Account) bool { return x.Name == a.Name }); i >= 0 {
			as[i] = a
			return as, nil
		}
		return append(as, a), nil
	})
}

// RemoveAccount takes an account from pao.yaml.
func (s *Store) RemoveAccount(name string) (Result, error) {
	return s.accounts(func(as []Account) ([]Account, error) {
		i := slices.IndexFunc(as, func(x Account) bool { return x.Name == name })
		if i < 0 {
			return nil, fmt.Errorf("no account %q", name)
		}
		return slices.Delete(as, i, i+1), nil
	})
}

func (s *Store) accounts(fn func([]Account) ([]Account, error)) (Result, error) {
	return s.change(func(m *model) error {
		as, err := accountsIn(m.paoBefore)
		if err != nil {
			return fmt.Errorf("%s: %w", s.path, err)
		}
		if as, err = fn(as); err != nil {
			return err
		}
		m.pao, err = withAccounts(m.paoBefore, as)
		return err
	})
}

func (s *Store) edit(person string, fn func(*Person) error) (Result, error) {
	return s.change(func(m *model) error {
		p, err := m.person(person)
		if err != nil {
			return err
		}
		return fn(p)
	})
}
