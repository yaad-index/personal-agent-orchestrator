package config

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// A profile is a template and an agent is an instance of one, never the same
// record (ADR-0065 point 5). A template, a file in the profiles directory named
// by its file, holds how to run a backend. Every agent is started from one
// (ADR-0146): no agent is listed in configuration.

// ErrLegacyProfile is a profile that still holds an agent's identity, from
// before profiles and agents were separate (ADR-0065 point 5).
var ErrLegacyProfile = errors.New("holds an agent (a name, tags, a workdir, a user or another agent's own setting), not a template: profiles and agents are now separate files (ADR-0065)")

// instanceFields reports which of an agent's own settings p carries, by their
// names in a file.
func instanceFields(p core.Profile) []string {
	var out []string
	add := func(set bool, name string) {
		if set {
			out = append(out, name)
		}
	}
	add(p.Name != "", "name")
	add(len(p.Tags) > 0, "tags")
	add(p.Workdir != "", "workdir")
	add(p.User != "", "user")

	add(p.Mode != "", "mode")
	return out
}

// ParseTemplate reads a template: a profile with nothing of any one agent's in
// it. One that still holds an agent is ErrLegacyProfile.
func ParseTemplate(b []byte) (core.Profile, error) { return Loader{}.ParseTemplate(b) }

func (ld Loader) ParseTemplate(b []byte) (core.Profile, error) {
	// An instance has a directory path. A template can only specify a source.
	// Normalize the two overloaded keys before strict decoding.
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return core.Profile{}, err
	}
	if len(doc.Content) > 0 && doc.Content[0].Kind == yaml.MappingNode {
		fields := doc.Content[0].Content
		for i := 0; i < len(fields); i += 2 {
			key, value := fields[i], fields[i+1]
			if key.Value == "workdir" && value.Kind == yaml.MappingNode {
				key.Value = "workdir_source"
			}
			if key.Value == "tools" && value.Kind == yaml.SequenceNode {
				key.Value = "launch_tools"
			}
		}
		data, err := yaml.Marshal(&doc)
		if err != nil {
			return core.Profile{}, err
		}
		b = data
	}
	var p core.Profile
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&p); err != nil {
		return core.Profile{}, errors.New(strings.TrimSpace(err.Error()))
	}
	if err := CheckTemplate(p); err != nil {
		return core.Profile{}, err
	}
	if err := checkPrompts(p); err != nil {
		return core.Profile{}, err
	}
	if err := checkInstructions(p); err != nil {
		return core.Profile{}, err
	}
	if err := ld.checkCompactHowTo(p); err != nil {
		return core.Profile{}, err
	}
	return p, nil
}

// CheckTemplate refuses a template that carries anything of one agent's own:
// ErrLegacyProfile, naming what it carries.
func CheckTemplate(p core.Profile) error {
	if own := instanceFields(p); len(own) > 0 {
		return fmt.Errorf("%w (it sets %s)", ErrLegacyProfile, strings.Join(own, ", "))
	}
	return nil
}

// Templates are the node's templates by name.
type Templates map[string]core.Profile

// LoadTemplates reads every template in dir, each named by its file.
func LoadTemplates(dir string) (Templates, error) { return Loader{}.LoadTemplates(dir) }

func (ld Loader) LoadTemplates(dir string) (Templates, error) {
	files, err := ld.TemplatePaths(dir)
	if err != nil {
		return nil, err
	}
	out := Templates{}
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".yaml")
		if !namePattern.MatchString(name) {
			return nil, fmt.Errorf("%s: a template is named by its file: lowercase letters, digits, '-' or '_'", f)
		}
		b, err := ld.ReadTemplate(f)
		if err != nil {
			return nil, err
		}
		t, err := ld.ParseTemplate(b)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		out[name] = t
	}
	return out, nil
}
