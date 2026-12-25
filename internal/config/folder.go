package config

import (
	"bytes"
	"encoding/json"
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

	"go.yaml.in/yaml/v3"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/grants"
)

// The configuration folder (simplification plan, section 8): pao.yaml beside
// people/<name>/ directories and access.yaml. Configuration is what the operator
// decides, typed or written through the Store; state is what pao learns while
// running, under state_dir. Nothing in the folder is binary.
//
//	pao.yaml                       node settings (operator; pao rewrites only accounts:)
//	access.yaml                    grants beyond ownership
//	people/<name>/index.yaml       the person: operator flag, handles, base channel, tags, skills
//	people/<name>/channels.yaml    this person's channels
//	people/<name>/routes.yaml      streams, standing bindings, default agents
//	people/<name>/trusted.yaml     remembered "always" answers
const (
	// PeopleDir is the directory of people, beside pao.yaml. Its existence is what
	// says the node is on the folder layout; until then managed.yaml is read.
	PeopleDir = "people"
	// AccessFile holds the grants beyond ownership.
	AccessFile = "access.yaml"

	indexFile    = "index.yaml"
	channelsFile = "channels.yaml"
	routesFile   = "routes.yaml"
	trustedFile  = "trusted.yaml"

	// MaxHandleLen bounds a handle's id, which is opaque to pao.
	MaxHandleLen = 256
)

// personNamePattern is what a person's directory is named: the subject name.
var personNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// Person is one person of the node: what index.yaml says, and what lies beside
// it. A person's channels, routes and trusted answers are theirs, because a
// channel is bound to a person, not to the node.
type Person struct {
	// Name is the person's directory name, and their subject name. It is not in
	// index.yaml.
	Name string `yaml:"-"`
	// Operator marks a person acting as the operator.
	Operator bool `yaml:"operator,omitempty"`
	// Handles is the person's identity: one id per provider, the platform's own
	// authenticated value. A (provider, id) pair belongs to one person only.
	Handles map[string]string `yaml:"handles,omitempty"`
	// BaseChannel is the channel where pao asks about the person's agents and
	// tells of them; empty means their private conversation.
	BaseChannel string `yaml:"base_channel,omitempty"`
	// Tags are the tags the person carries, which bound what they may give.
	Tags []string `yaml:"tags,omitempty"`
	// Skills is the person's own skills source.
	Skills string `yaml:"skills,omitempty"`
	// Attachments are the person's tokens for outside systems, by system.
	Attachments map[string]string `yaml:"attachments,omitempty"`

	// Channels are the person's channels, from channels.yaml.
	Channels []Channel `yaml:"-"`
	// Routes is the person's output routing, from routes.yaml.
	Routes Routes `yaml:"-"`
	// Trusted are the person's remembered allows, from trusted.yaml.
	Trusted []gate.Rule `yaml:"-"`
}

// Routes is one person's output routing.
type Routes struct {
	// Streams is the stream binding set through the stream control, by agent.
	Streams map[string]StreamRoute `yaml:"streams,omitempty"`
	// Bindings are the person's standing bindings.
	Bindings []Binding `yaml:"bindings,omitempty"`
	// Defaults is the default agent of each channel, by channel (or group name).
	Defaults map[string]string `yaml:"defaults,omitempty"`
}

// StreamRoute is one agent's stream binding as the node keeps it.
type StreamRoute struct {
	Channel string `yaml:"channel"`
	Level   int    `yaml:"level,omitempty"`
	Viewer  string `yaml:"viewer,omitempty"`
}

// MarshalYAML writes the level as a number, or "log" for the highest.
func (l BindingLevel) MarshalYAML() (any, error) {
	if int(l) == core.LevelLog {
		return LevelLog, nil
	}
	return int(l), nil
}

// channelsDoc, trustedDoc and accessDoc are the shapes of their files.
type channelsDoc struct {
	Channels []Channel `yaml:"channels"`
}

type trustedDoc struct {
	Rules []map[string]any `yaml:"rules"`
}

// AccessGrant is one grant of access.yaml: the stored form of an access.Grant.
type AccessGrant = grants.Entry

type accessDoc struct {
	Grants []accessEntry `yaml:"grants"`
}

type accessEntry struct {
	Subject string `yaml:"subject"`
	Kind    string `yaml:"kind"`
	Name    string `yaml:"name,omitempty"`
	Tag     string `yaml:"tag,omitempty"`
}

func (a accessEntry) entry() grants.Entry {
	return grants.Entry{Subject: a.Subject, Kind: a.Kind, Name: a.Name, Tag: a.Tag}
}

// header opens every file pao writes in the folder, so whoever reads it knows
// who writes it.
const header = "# Written by pao. Change this in pao's management UI or by hand and run\n# `pao reload`; an edit made here while pao runs may be overwritten.\n"

// source reads the folder's files: the ones on disk, and over them the ones a
// candidate changes, which is how a change is checked before it is written. A
// candidate's nil content is a file the candidate removes.
type source struct {
	root    string
	overlay map[string][]byte
}

func (s source) read(path string) ([]byte, error) {
	if b, ok := s.overlay[path]; ok {
		if b == nil {
			return nil, fs.ErrNotExist
		}
		return b, nil
	}
	return os.ReadFile(path)
}

// exists reports whether a file is there.
func (s source) exists(path string) bool {
	_, err := s.read(path)
	return err == nil
}

func (s source) dirExists(path string) bool {
	for p, b := range s.overlay {
		if b != nil && strings.HasPrefix(p, path+string(filepath.Separator)) {
			return true
		}
	}
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

// peopleNames are the directories under people/, sorted.
func (s source) peopleNames() ([]string, error) {
	dir := filepath.Join(s.root, PeopleDir)
	names := map[string]bool{}
	ents, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for _, e := range ents {
		if e.IsDir() {
			names[e.Name()] = true
		}
	}
	for p, b := range s.overlay {
		rel, err := filepath.Rel(dir, p)
		if err != nil || strings.HasPrefix(rel, "..") {
			continue
		}
		if name, _, ok := strings.Cut(rel, string(filepath.Separator)); ok && b != nil {
			names[name] = true
		}
	}
	return slices.Sorted(maps.Keys(names)), nil
}

// decodeStrict decodes b into into, unknown keys an error.
func decodeStrict(path string, b []byte, into any) error {
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(into); err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("%s: %s", path, strings.TrimSpace(err.Error()))
	}
	return nil
}

// decodeOptional decodes the file at path if it is there.
func (s source) decodeOptional(path string, into any) (bool, error) {
	b, err := s.read(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, decodeStrict(path, b, into)
}

// folder is the folder as files hold it, before the node's own checks.
type folder struct {
	people []Person
	grants []grants.Entry
}

// readFolder reads people/ and access.yaml. active is false when the node is not
// on the folder layout.
func (s source) readFolder() (f folder, active bool, err error) {
	if !s.dirExists(filepath.Join(s.root, PeopleDir)) {
		return folder{}, false, nil
	}
	names, err := s.peopleNames()
	if err != nil {
		return folder{}, true, err
	}
	for _, name := range names {
		p, err := s.readPerson(name)
		if err != nil {
			return folder{}, true, err
		}
		f.people = append(f.people, p)
	}
	var ad accessDoc
	if _, err := s.decodeOptional(filepath.Join(s.root, AccessFile), &ad); err != nil {
		return folder{}, true, err
	}
	for _, e := range ad.Grants {
		f.grants = append(f.grants, e.entry())
	}
	return f, true, nil
}

func (s source) readPerson(name string) (Person, error) {
	dir := filepath.Join(s.root, PeopleDir, name)
	p := Person{Name: name}
	if _, err := s.decodeOptional(filepath.Join(dir, indexFile), &p); err != nil {
		return Person{}, err
	}
	var cd channelsDoc
	if _, err := s.decodeOptional(filepath.Join(dir, channelsFile), &cd); err != nil {
		return Person{}, err
	}
	p.Channels = cd.Channels
	if _, err := s.decodeOptional(filepath.Join(dir, routesFile), &p.Routes); err != nil {
		return Person{}, err
	}
	var td trustedDoc
	trustedPath := filepath.Join(dir, trustedFile)
	if _, err := s.decodeOptional(trustedPath, &td); err != nil {
		return Person{}, err
	}
	for i, m := range td.Rules {
		r, err := ruleOf(m)
		if err != nil {
			return Person{}, fmt.Errorf("%s: rules[%d]: %w", trustedPath, i, err)
		}
		p.Trusted = append(p.Trusted, r)
	}
	return p, nil
}

// ruleOf reads a remembered allow from its YAML form, which is the policy's own
// JSON form written as YAML, so one rule is one shape wherever it is kept.
func ruleOf(m map[string]any) (gate.Rule, error) {
	b, err := json.Marshal(m)
	if err != nil {
		return gate.Rule{}, err
	}
	var r gate.Rule
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return gate.Rule{}, err
	}
	return r, r.Check()
}

func ruleMap(r gate.Rule) (map[string]any, error) {
	b, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	return m, json.Unmarshal(b, &m)
}

// checkFolder holds the folder to what a load holds the node to: it is refused
// whole, naming the file, and nothing of it is taken. o has its channels and
// providers.
func checkFolder(root string, f folder, o Orchestrator, providers map[string]bool) error {
	handles := map[string]string{} // provider NUL id -> where
	for _, p := range f.people {
		dir := filepath.Join(root, PeopleDir, p.Name)
		at := filepath.Join(dir, indexFile)
		if !personNamePattern.MatchString(p.Name) {
			return fmt.Errorf("%s: a person's directory is named for their subject: lowercase letters, digits, '-' or '_', at most 32", dir)
		}
		for _, provider := range slices.Sorted(maps.Keys(p.Handles)) {
			id := p.Handles[provider]
			switch {
			case !providers[provider]:
				return fmt.Errorf("%s: handles: provider %q is not configured", at, provider)
			case id == "" || len(id) > MaxHandleLen || strings.ContainsRune(id, 0):
				return fmt.Errorf("%s: handles.%s: an id is 1 to %d bytes, with no NUL", at, provider, MaxHandleLen)
			}
			key := provider + "\x00" + id
			if prev, dup := handles[key]; dup {
				return fmt.Errorf("%s: handles.%s: %s is already %s's, at %s; a handle is one person's", at, provider, id, filepath.Base(filepath.Dir(prev)), prev)
			}
			handles[key] = at
		}
		for _, t := range p.Tags {
			if err := CheckTagName(t); err != nil {
				return fmt.Errorf("%s: tags: %w", at, err)
			}
		}
		if p.BaseChannel != "" && !slices.ContainsFunc(o.Channels, func(c Channel) bool { return c.Name == p.BaseChannel && c.Owner == p.Name }) {
			return fmt.Errorf("%s: base_channel: %q is not a channel of %s", at, p.BaseChannel, p.Name)
		}
		trusted := filepath.Join(dir, trustedFile)
		for i, r := range p.Trusted {
			if err := r.Check(); err != nil {
				return fmt.Errorf("%s: rules[%d]: %w", trusted, i, err)
			}
		}
	}
	for i, e := range f.grants {
		if _, err := e.Grant(); err != nil {
			return fmt.Errorf("%s: grants[%d]: %w", filepath.Join(root, AccessFile), i, err)
		}
	}
	return nil
}

// checkRoutes holds each person's routes to the node's agents and channels, as
// the node's own bindings are held. A binding follows only its owner's agents,
// and an agent's stream and a channel's default are its person's own.
func checkRoutes(root string, f folder, o Orchestrator, agents map[string]string) error {
	k := BindingKnown{
		Agent:    func(name string) bool { _, ok := agents[name]; return ok },
		Groups:   map[string]bool{},
		Channels: map[string]bool{},
		Level:    o.Level,
	}
	owners := map[string]string{} // channel or group name -> owning person
	for _, c := range o.Channels {
		k.Channels[c.Name] = true
		owners[c.Name] = c.Owner
		for _, g := range c.Groups {
			for _, n := range g.Names() {
				k.Groups[n] = true
				owners[n], owners["group:"+n] = c.Owner, c.Owner
			}
		}
	}
	seen := map[string]string{}
	for _, p := range f.people {
		at := filepath.Join(root, PeopleDir, p.Name, routesFile)
		for i := range p.Routes.Bindings {
			b := &p.Routes.Bindings[i]
			where := fmt.Sprintf("%s: bindings[%d]", at, i)
			if err := CheckBinding(b, k); err != nil {
				return fmt.Errorf("%s: %w", where, err)
			}
			if agents[b.Agent] != p.Name {
				return fmt.Errorf("%s: agent %q is %s's, and these routes are %s's", where, b.Agent, agents[b.Agent], p.Name)
			}
			if err := CheckBindingOwner(*b, agents[b.Agent], o.Channels, o.Owner); err != nil {
				return fmt.Errorf("%s: %w", where, err)
			}
			if prev, dup := seen[b.Key()]; dup {
				return fmt.Errorf("%s: agent %q is already bound to %s, at %s", where, b.Agent, b.To, prev)
			}
			seen[b.Key()] = where
		}
		for _, agent := range slices.Sorted(maps.Keys(p.Routes.Streams)) {
			st := p.Routes.Streams[agent]
			switch {
			case agents[agent] != p.Name:
				return fmt.Errorf("%s: streams.%s: the agent is %s's, and these routes are %s's", at, agent, orNobody(agents[agent]), p.Name)
			case !k.Channels[st.Channel]:
				return fmt.Errorf("%s: streams.%s: no channel is named %q", at, agent, st.Channel)
			case owners[st.Channel] != p.Name:
				return fmt.Errorf("%s: streams.%s: channel %q is %s's", at, agent, st.Channel, orNobody(owners[st.Channel]))
			}
		}
		for _, ch := range slices.Sorted(maps.Keys(p.Routes.Defaults)) {
			agent := p.Routes.Defaults[ch]
			switch {
			case !defaultKnown(k, ch):
				return fmt.Errorf("%s: defaults.%s: no channel or group is named so", at, ch)
			case owners[ch] != p.Name:
				return fmt.Errorf("%s: defaults.%s: that channel is %s's", at, ch, orNobody(owners[ch]))
			case agents[agent] != p.Name:
				return fmt.Errorf("%s: defaults.%s: agent %q is %s's; a channel's agent is its owner's (ADR-0058 point 9)", at, ch, agent, orNobody(agents[agent]))
			}
		}
	}
	return nil
}

func orNobody(s string) string {
	if s == "" {
		return "nobody"
	}
	return s
}

// header-carrying encodings of the folder's files.

func encodeFile(v any) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString(header)
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// fileKind names a file of a person by its place.
type fileKind string

const (
	kindIndex    fileKind = indexFile
	kindChannels fileKind = channelsFile
	kindRoutes   fileKind = routesFile
	kindTrusted  fileKind = trustedFile
)

// render is the content of a person's file, or nil when the file would hold
// nothing, so a person with no routes has no routes.yaml.
func (p Person) render(k fileKind) ([]byte, error) {
	switch k {
	case kindIndex:
		return encodeFile(p)
	case kindChannels:
		if len(p.Channels) == 0 {
			return nil, nil
		}
		return encodeFile(channelsDoc{Channels: p.Channels})
	case kindRoutes:
		if len(p.Routes.Streams) == 0 && len(p.Routes.Bindings) == 0 && len(p.Routes.Defaults) == 0 {
			return nil, nil
		}
		return encodeFile(p.Routes)
	case kindTrusted:
		if len(p.Trusted) == 0 {
			return nil, nil
		}
		td := trustedDoc{}
		for _, r := range p.Trusted {
			m, err := ruleMap(r)
			if err != nil {
				return nil, err
			}
			td.Rules = append(td.Rules, m)
		}
		return encodeFile(td)
	}
	return nil, fmt.Errorf("no such file %q", k)
}

var personFiles = []fileKind{kindIndex, kindChannels, kindRoutes, kindTrusted}

func renderAccess(gs []grants.Entry) ([]byte, error) {
	if len(gs) == 0 {
		return nil, nil
	}
	d := accessDoc{}
	for _, e := range gs {
		d.Grants = append(d.Grants, accessEntry{Subject: e.Subject, Kind: e.Kind, Name: e.Name, Tag: e.Tag})
	}
	return encodeFile(d)
}

// grantOf is an access.Grant of an entry, for the callers that hold one.
func grantOf(g access.Grant) grants.Entry { return grants.EntryOf(g) }

// defaultKnown reports whether a defaults key names a channel, or a group as
// group:<name>, which is how a group's default is kept.
func defaultKnown(k BindingKnown, key string) bool {
	if name, ok := strings.CutPrefix(key, "group:"); ok {
		return k.Groups[name]
	}
	return k.Channels[key]
}
