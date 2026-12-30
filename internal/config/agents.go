package config

import (
	"bytes"
	"errors"
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// A profile describes how to start an agent. The agent gets its own identity
// at launch (ADR-0153).

// ErrLegacyProfile is a profile that still holds an agent's identity, from
// before profiles and agents were separate (ADR-0065 point 5).
var ErrLegacyProfile = errors.New("holds an agent (a name, tags, a workdir, a user or another agent's own setting), remove those settings from the profile (ADR-0065)")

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

// DecodeProfileFields reads a profile with nothing of any one agent's in
// it. One that still holds an agent is ErrLegacyProfile.
func DecodeProfileFields(b []byte) (core.Profile, error) { return Loader{}.DecodeProfileFields(b) }

func (ld Loader) DecodeProfileFields(b []byte) (core.Profile, error) {
	// An instance has a directory path. A profile can only specify a source.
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
		return p, errors.New(strings.TrimSpace(err.Error()))
	}
	if err := checkInstanceFields(p); err != nil {
		return p, err
	}
	if err := checkPrompts(p); err != nil {
		return p, err
	}
	if err := checkInstructions(p); err != nil {
		return p, err
	}
	if err := ld.checkCompactHowTo(p); err != nil {
		return p, err
	}
	return p, nil
}

// checkInstanceFields refuses a profile that carries anything of one agent's own:
// ErrLegacyProfile, naming what it carries.
func checkInstanceFields(p core.Profile) error {
	if own := instanceFields(p); len(own) > 0 {
		return fmt.Errorf("%w (it sets %s)", ErrLegacyProfile, strings.Join(own, ", "))
	}
	return nil
}
