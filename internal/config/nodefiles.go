package config

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Edit distinguishes creation from replacement even if the file changes
// between a tool call and preparation of its proposal.
type Edit string

const (
	Create  Edit = "create"
	Replace Edit = "edit"
	Remove  Edit = "remove"
	// Set creates the entry or replaces the one there.
	Set Edit = "set"
)

func (e Edit) check(name string, exists bool) error {
	switch e {
	case Create:
		if exists {
			return fmt.Errorf("%q already exists", name)
		}
	case Replace, Remove:
		if !exists {
			return fmt.Errorf("%q does not exist", name)
		}
	case Set:
	default:
		return fmt.Errorf("unknown edit %q", e)
	}
	return nil
}

// definition requires one mapping. Keep the node intact so the loader sees
// duplicate keys, unknown fields and explicit zero values.
func definition(edit Edit, text string) (any, error) {
	if edit == Remove {
		if text != "" {
			return nil, errors.New("remove takes no definition")
		}
		return nil, nil
	}
	dec := yaml.NewDecoder(strings.NewReader(text))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("expected a YAML mapping")
	}
	if err := dec.Decode(&yaml.Node{}); err != io.EOF {
		return nil, errors.New("expected one YAML document")
	}
	return doc.Content[0], nil
}

// EditTag changes one named bundle, preserving every other bundle.
func EditTag(edit Edit, name, text string) Change {
	return Change{fn: func(m *model) error {
		if err := CheckTagName(name); err != nil {
			return err
		}
		tags, err := keyIn(m.current(), KeyTags)
		if err != nil {
			return err
		}
		exists := false
		if tags != nil {
			for i := 0; i < len(tags.Content); i += 2 {
				if tags.Content[i].Value == name {
					exists = true
					break
				}
			}
		}
		if err := edit.check(name, exists); err != nil {
			return err
		}
		def, err := definition(edit, text)
		if err != nil {
			return err
		}
		return TagChange(name, def).fn(m)
	}}
}

type profileEdit struct {
	edit       Edit
	name, text string
}

// EditProfile changes a template in profiles_dir, never an agent instance.
func EditProfile(edit Edit, name, text string) Change {
	return Change{profile: &profileEdit{edit, name, text}}
}

// TemplatePaths and ReadTemplate present the same candidate to the
// template and launch-profile loaders, including adds and removals.
func (ld Loader) TemplatePaths(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var paths []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".yaml") {
			paths = append(paths, filepath.Join(dir, entry.Name()))
		}
	}
	for path, data := range ld.overlay {
		if filepath.Dir(path) != filepath.Clean(dir) || !strings.HasSuffix(path, ".yaml") {
			continue
		}
		i, found := slices.BinarySearch(paths, path)
		if data == nil && found {
			paths = slices.Delete(paths, i, i+1)
		}
		if data != nil && !found {
			paths = slices.Insert(paths, i, path)
		}
	}
	return paths, nil
}

func (ld Loader) ReadTemplate(path string) ([]byte, error) {
	if data, ok := ld.overlay[path]; ok {
		if data == nil {
			return nil, os.ErrNotExist
		}
		return data, nil
	}
	return os.ReadFile(path)
}

func profileContents(path string) (string, bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if !info.Mode().IsRegular() {
		return "", false, errors.New("expected a regular profile file")
	}
	b, err := os.ReadFile(path)
	return string(b), true, err
}

func (s *Store) proposeProfile(e *profileEdit) (*Proposal, error) {
	if !namePattern.MatchString(e.name) {
		return nil, fmt.Errorf("invalid profile name %q", e.name)
	}
	if _, err := definition(e.edit, e.text); err != nil {
		return nil, err
	}
	fp, err := s.fingerprint()
	if err != nil {
		return nil, err
	}
	before, err := s.ld.Load(s.path)
	if err != nil {
		return nil, err
	}
	dir := before.Orchestrator.ProfilesDir
	path := filepath.Join(dir, e.name+".yaml")
	old, exists, err := profileContents(path)
	if err != nil {
		return nil, err
	}
	if err := e.edit.check(e.name, exists); err != nil {
		return nil, err
	}
	if exists && old == e.text && e.edit != Remove {
		return nil, nil
	}
	var data []byte
	if e.edit != Remove {
		data = []byte(e.text)
	}
	overlay := map[string][]byte{path: data}
	after, err := s.check(overlay)
	if err != nil {
		return nil, err
	}
	return &Proposal{
		store: s, fp: fp, overlay: overlay, Before: before, After: after,
		profilePath: path, profileExists: exists, profileBefore: old,
		Changes: []Changed{{Where: path, Before: old, After: e.text}},
	}, nil
}

// TagRead holds either the defined names or one editable bundle and the
// names of secrets bound to it outside the bundle.
type TagRead struct {
	Tags    []string `json:"tags,omitzero"`
	Name    string   `json:"name,omitempty"`
	YAML    string   `json:"yaml,omitempty"`
	Secrets []string `json:"secrets,omitempty"`
}

// ReadTag reads the file EditTag edits, including changes awaiting restart.
// Decode before resolving paths or loading credentials. Only the typed bundle
// is serialized, so comments and secret sources never travel with it.
func (s *Store) ReadTag(name string) (TagRead, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var o Orchestrator
	if err := decodeFile(s.path, &o); err != nil {
		// A decoder error can quote unrelated configuration.
		return TagRead{}, errors.New("cannot read tag definitions from configuration")
	}
	if name == "" {
		names := slices.AppendSeq(make([]string, 0, len(o.Tags)), maps.Keys(o.Tags))
		slices.Sort(names)
		return TagRead{Tags: names}, nil
	}
	b, ok := o.Tags[name]
	if !ok {
		return TagRead{}, fmt.Errorf("unknown tag %q", name)
	}
	data, err := yaml.Marshal(b)
	if err != nil {
		return TagRead{}, errors.New("cannot encode tag definition")
	}
	result := TagRead{Name: name, YAML: string(data)}
	for _, secret := range o.Secrets {
		if slices.Contains(secret.Tags, name) {
			result.Secrets = append(result.Secrets, secret.Name)
		}
	}
	slices.Sort(result.Secrets)
	return result, nil
}
