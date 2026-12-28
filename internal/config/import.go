package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"

	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/grants"
	"github.com/yaad-index/personal-agent-orchestrator/internal/invites"
)

// The state files an older node kept its configuration in, by name in state_dir
// (and managed.yaml beside pao.yaml).
const (
	legacyGrants   = "grants.json"
	legacyBindings = "bindings.json"
	legacyStreams  = "streams.json"
	legacyDefaults = "channel-defaults.json"
	legacyPolicy   = "policy.json"
	legacyIdentity = "identity.db"

	// InvitesDB is the pending invitations, in state_dir.
	InvitesDB = "invites.db"
)

// ImportReport is what an import did.
type ImportReport struct {
	// Written are the files it made.
	Written []string
	// Skipped are the files it left because they were there already.
	Skipped []string
	// Invites is how many pending invitations it copied to invites.db.
	Invites int
}

// Import makes the configuration folder from an older node's state files: the
// persons and handles of identity.db, managed.yaml's channels, grants.json,
// bindings.json, streams.json, channel-defaults.json and policy.json's
// remembered allows. It is the first start's step, and:
//
//   - The originals are never modified or removed; a downgrade reads them as
//     before. identity.db is opened read only.
//   - It is idempotent: a file of the folder that is there is skipped, not
//     overwritten, so a second run writes nothing.
//   - The folder it would make is checked whole, as a load checks it, before
//     anything is written; if it would be refused, nothing is written and the
//     error says why. What an old node dropped as stale when it loaded (a
//     binding whose agent is gone) is dropped here, and said.
//   - Every file it writes is logged through logf.
//
// A node with nothing to import is given an empty people/ directory, which is
// what says it is on the folder layout.
func (ld Loader) Import(path string, logf func(msg string, args ...any)) (ImportReport, error) {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	var rep ImportReport
	root := filepath.Dir(path)
	// A node that has the folder has adopted it: what the folder lacks is what
	// the Store removed, not what the import missed, so it is not made again.
	if (source{root: root}).dirExists(filepath.Join(root, PeopleDir)) {
		return rep, nil
	}
	legacy := ld
	legacy.ignoreFolder, legacy.overlay = true, nil
	cfg, err := legacy.load(path, nil)
	if err != nil {
		return rep, err
	}
	o := cfg.Orchestrator
	im := &importer{root: root, cfg: cfg, logf: logf, people: map[string]*Person{}, users: map[string]string{}}
	for _, p := range cfg.Profiles {
		im.users[p.Name] = p.User
	}
	if err := im.collect(o); err != nil {
		return rep, err
	}
	want, err := im.files()
	if err != nil {
		return rep, err
	}
	// what is there already stays as it is
	src := source{root: root}
	for p := range want {
		if src.exists(p) {
			rep.Skipped = append(rep.Skipped, p)
			delete(want, p)
		}
	}
	slices.Sort(rep.Skipped)
	// the whole folder, as it would be, is held to the load before it is written
	if len(want) > 0 {
		check := ld
		check.overlay = want
		if _, err := check.load(path, nil); err != nil {
			return rep, fmt.Errorf("import refused, nothing written: %w", err)
		}
	}
	// The invitations are made whole first, and people/, which says the layout
	// is adopted, last: a failure anywhere before it leaves a node a retry
	// finishes, and an invites.db that is there is complete (it is moved into
	// place whole), so it is kept as it is, not copied again.
	n, err := invites.ImportLegacy(filepath.Join(o.StateDir, legacyIdentity), filepath.Join(o.StateDir, InvitesDB), time.Now())
	if err != nil {
		return rep, fmt.Errorf("copy the pending invitations: %w", err)
	}
	if n > 0 {
		logf("import: pending invitations copied", "file", filepath.Join(o.StateDir, InvitesDB), "count", n)
	}
	rep.Invites = n
	if err := writeImport(root, want, &rep, logf); err != nil {
		return rep, err
	}
	return rep, nil
}

// rename moves a staged file into place; a test replaces it to stop an import half way.
var rename = os.Rename

// writeImport writes the files into a staging directory beside the folder and
// moves them into place, the people/ directory last and whole, so a node that
// stops half way has not yet adopted the layout.
func writeImport(root string, want map[string][]byte, rep *ImportReport, logf func(string, ...any)) error {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(root, ".pao-import-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(stage) }()
	paths := slices.Sorted(maps.Keys(want))
	for _, p := range paths {
		rel, _ := filepath.Rel(root, p)
		if err := os.MkdirAll(filepath.Dir(filepath.Join(stage, rel)), 0o700); err != nil {
			return err
		}
		if err := writeWhole(filepath.Join(stage, rel), want[p]); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Join(stage, PeopleDir), 0o700); err != nil {
		return err
	}
	// access.yaml first: it is ignored until people/ exists
	for _, p := range paths {
		if p == filepath.Join(root, AccessFile) {
			if err := os.Rename(filepath.Join(stage, AccessFile), p); err != nil {
				return err
			}
			rep.Written = append(rep.Written, p)
			logf("import: wrote", "file", p)
		}
	}
	peopleDir := filepath.Join(root, PeopleDir)
	if _, err := os.Stat(peopleDir); errors.Is(err, fs.ErrNotExist) {
		if err := rename(filepath.Join(stage, PeopleDir), peopleDir); err != nil {
			return err
		}
		for _, p := range paths {
			if strings.HasPrefix(p, peopleDir+string(filepath.Separator)) {
				rep.Written = append(rep.Written, p)
				logf("import: wrote", "file", p)
			}
		}
		return nil
	}
	for _, p := range paths {
		if !strings.HasPrefix(p, peopleDir+string(filepath.Separator)) {
			continue
		}
		rel, _ := filepath.Rel(root, p)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return err
		}
		if err := os.Rename(filepath.Join(stage, rel), p); err != nil {
			return err
		}
		rep.Written = append(rep.Written, p)
		logf("import: wrote", "file", p)
	}
	return nil
}

// importer gathers the folder from the old files.
type importer struct {
	root   string
	cfg    *Config
	logf   func(string, ...any)
	people map[string]*Person
	users  map[string]string // agent -> user
	grants []grants.Entry
}

func (im *importer) person(name string) *Person {
	p, ok := im.people[name]
	if !ok {
		p = &Person{Name: name}
		im.people[name] = p
	}
	return p
}

// readJSON reads an old state file; a missing one is nothing.
func readJSON(path string, into any) (bool, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(b, into); err != nil {
		return false, fmt.Errorf("%s: %w", path, err)
	}
	return true, nil
}

func (im *importer) collect(o Orchestrator) error {
	if err := im.identity(o); err != nil {
		return err
	}
	// managed.yaml's channels go to their owners
	for _, c := range o.Channels {
		if o.ManagedChannel(c.Name) {
			p := im.person(c.Owner)
			p.Channels = append(p.Channels, c)
		}
	}
	// grants
	var gd grants.Document
	if ok, err := readJSON(filepath.Join(o.StateDir, legacyGrants), &gd); err != nil {
		return err
	} else if ok {
		for _, e := range gd.Grants {
			if _, err := e.Grant(); err != nil {
				im.logf("import: a grant is not carried", "grant", e, "why", err.Error())
				continue
			}
			if !slices.Contains(im.grants, e) {
				im.grants = append(im.grants, e)
			}
		}
	}
	if err := im.routes(o); err != nil {
		return err
	}
	return im.trusted(o)
}

// identity reads identity.db, read only, for persons and handles.
func (im *importer) identity(o Orchestrator) error {
	path := filepath.Join(o.StateDir, legacyIdentity)
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	db, err := bolt.Open(path, 0o600, &bolt.Options{ReadOnly: true, Timeout: time.Second})
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	defer func() { _ = db.Close() }()
	type rec struct {
		Operator   bool     `json:"operator"`
		Permission string   `json:"permission"`
		Tags       []string `json:"tags"`
		Skills     string   `json:"skills"`
	}
	providers := map[string]bool{}
	for _, p := range o.Providers {
		providers[p.Name] = true
	}
	return db.View(func(tx *bolt.Tx) error {
		if b := tx.Bucket([]byte("subjects")); b != nil {
			if err := b.ForEach(func(k, v []byte) error {
				var r rec
				_ = json.Unmarshal(v, &r)
				p := im.person(string(k))
				p.Operator, p.Skills = r.Operator, r.Skills
				for _, t := range r.Tags {
					if CheckTagName(t) == nil {
						p.Tags = append(p.Tags, t)
					}
				}
				if r.Permission != "" {
					if slices.ContainsFunc(o.Channels, func(c Channel) bool { return c.Name == r.Permission && c.Owner == string(k) }) {
						p.BaseChannel = r.Permission
					} else {
						im.logf("import: a base channel is not carried", "person", string(k), "channel", r.Permission, "why", "it is not a channel of theirs")
					}
				}
				return nil
			}); err != nil {
				return err
			}
		}
		b := tx.Bucket([]byte("bindings"))
		if b == nil {
			return nil
		}
		return b.ForEach(func(k, v []byte) error {
			provider, id, _ := strings.Cut(string(k), "\x00")
			person, ok := im.people[string(v)]
			switch {
			case !ok:
				im.logf("import: a handle is not carried", "provider", provider, "id", id, "why", "no such person "+string(v))
			case !providers[provider]:
				im.logf("import: a handle is not carried", "person", person.Name, "provider", provider, "why", "no such provider is configured")
			case person.Handles[provider] != "":
				im.logf("import: a handle is not carried", "person", person.Name, "provider", provider, "id", id, "why", "a person has one handle per provider, and "+person.Handles[provider]+" is carried")
			default:
				if person.Handles == nil {
					person.Handles = map[string]string{}
				}
				person.Handles[provider] = id
			}
			return nil
		})
	})
}

// routes reads bindings.json, streams.json and channel-defaults.json, each
// entry going to the person it belongs to and each held to the checks a load
// makes, as the old node held them as it loaded.
func (im *importer) routes(o Orchestrator) error {
	var routes ManagedRoutes
	if im.cfg.ManagedRoutes != nil {
		routes = *im.cfg.ManagedRoutes
	}
	var saved []Binding
	if routes.Bindings != nil {
		saved = *routes.Bindings
	} else if _, err := readJSON(filepath.Join(o.StateDir, legacyBindings), &saved); err != nil {
		return err
	}
	for _, b := range saved {
		user := im.users[b.Agent]
		im.keep(user, "binding "+b.Agent+" -> "+b.To, func(p *Person) { p.Routes.Bindings = append(p.Routes.Bindings, b) })
	}
	var streams map[string]StreamRoute
	if routes.Streams != nil {
		streams = *routes.Streams
	} else if _, err := readJSON(filepath.Join(o.StateDir, legacyStreams), &streams); err != nil {
		return err
	}
	for _, agent := range slices.Sorted(maps.Keys(streams)) {
		s := streams[agent]
		im.keep(im.users[agent], "stream of "+agent, func(p *Person) {
			if p.Routes.Streams == nil {
				p.Routes.Streams = map[string]StreamRoute{}
			}
			p.Routes.Streams[agent] = StreamRoute{Channel: s.Channel, Level: s.Level, Viewer: s.Viewer}
		})
	}
	var defaults struct {
		Defaults map[string]string `json:"defaults"`
	}
	if routes.Assignments != nil {
		defaults.Defaults = routes.Assignments.Defaults
	} else if _, err := readJSON(filepath.Join(o.StateDir, legacyDefaults), &defaults); err != nil {
		return err
	}
	owners := map[string]string{}
	for _, c := range o.Channels {
		owners[c.Name] = c.Owner
		for _, g := range c.Groups {
			for _, n := range g.Names() {
				owners["group:"+n] = c.Owner
			}
		}
	}
	for _, ch := range slices.Sorted(maps.Keys(defaults.Defaults)) {
		agent := defaults.Defaults[ch]
		im.keep(owners[ch], "default agent of "+ch, func(p *Person) {
			if p.Routes.Defaults == nil {
				p.Routes.Defaults = map[string]string{}
			}
			p.Routes.Defaults[ch] = agent
		})
	}
	return nil
}

// keep adds one entry to a person's routes if the entry alone, with the person
// as it stands, passes the load's checks; if not, it says why and leaves it.
func (im *importer) keep(person, what string, add func(*Person)) {
	if person == "" {
		im.logf("import: not carried", "entry", what, "why", "it belongs to no person")
		return
	}
	trial := Person{Name: person}
	add(&trial)
	f := folder{people: []Person{trial}}
	if err := checkRoutes(im.root, f, im.cfg.Orchestrator, im.users); err != nil {
		im.logf("import: not carried", "entry", what, "why", err.Error())
		return
	}
	add(im.person(person))
}

// trusted reads policy.json's remembered allows and gives them to the node's
// owner: the policy never said whose they were.
func (im *importer) trusted(o Orchestrator) error {
	var rules []gate.Rule
	path := filepath.Join(o.StateDir, legacyPolicy)
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, &rules); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if len(rules) == 0 {
		return nil
	}
	owner := o.Owner
	if owner == "" {
		var ops []string
		for name, p := range im.people {
			if p.Operator {
				ops = append(ops, name)
			}
		}
		if len(ops) == 1 {
			owner = ops[0]
		}
	}
	if owner == "" {
		im.logf("import: remembered allows are not carried", "file", path, "why", "the node has no owner, and no single operator, to give them to")
		return nil
	}
	p := im.person(owner)
	for _, r := range rules {
		if err := r.Check(); err != nil {
			im.logf("import: a remembered allow is not carried", "tool", r.Tool, "why", err.Error())
			continue
		}
		if !slices.ContainsFunc(p.Trusted, func(x gate.Rule) bool { return sameRule(x, r) }) {
			p.Trusted = append(p.Trusted, r)
		}
	}
	return nil
}

// files renders the folder gathered.
func (im *importer) files() (map[string][]byte, error) {
	want := map[string][]byte{}
	dir := filepath.Join(im.root, PeopleDir)
	for _, name := range slices.Sorted(maps.Keys(im.people)) {
		if !personNamePattern.MatchString(name) {
			im.logf("import: a person is not carried", "name", name, "why", "a directory is named for a subject: lowercase letters, digits, '-' or '_'")
			continue
		}
		p := *im.people[name]
		for _, k := range personFiles {
			b, err := p.render(k)
			if err != nil {
				return nil, err
			}
			if b != nil || k == kindIndex {
				want[filepath.Join(dir, name, string(k))] = b
			}
		}
	}
	if b, err := renderAccess(im.grants); err != nil {
		return nil, err
	} else if b != nil {
		want[filepath.Join(im.root, AccessFile)] = b
	}
	return want, nil
}
