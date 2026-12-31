package config

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"

	"github.com/yaad-index/personal-agent-orchestrator/internal/skills"
)

// Schema combines the folder's typed YAML loader with the checks owned by
// adapters. The node supplies these to avoid importing its plugins here.
// Checks are read-only and must tolerate errors elsewhere in the snapshot.
type Schema struct {
	Loader
	Providers func(string, Orchestrator) error
	Trigger   func(*Config) error
	Injection func(*Config) error
	// PersonalSkills includes external overrides in an explicit audit. A
	// temporarily unavailable personal source must not prevent a node reload.
	PersonalSkills bool
}

// Check discovers the whole setup from its node file. An invalid snapshot
// never escapes to a caller, even when some files loaded successfully.
func (s Schema) Check(path string) (*Config, error) {
	return s.loadFolder(path, nil)
}

// CheckAdapters also applies to an in-memory proposal. Check each template
// separately against the same profiles and tags so a broken one cannot mask
// another. The trigger engine owns the template format.
func (s Schema) CheckAdapters(path string, cfg *Config) error {
	var errs problems
	if s.Providers != nil {
		errs.add(s.Providers(path, cfg.Orchestrator))
	}
	if s.Trigger != nil {
		for _, name := range slices.Sorted(maps.Keys(cfg.TriggerFiles)) {
			one := *cfg
			one.TriggerFiles = map[string][]byte{name: cfg.TriggerFiles[name]}
			errs.add(s.Trigger(&one))
		}
	}
	if s.Injection != nil {
		errs.add(s.Injection(cfg))
	}
	if s.PersonalSkills {
		for _, p := range cfg.People {
			if p.Skills != "" {
				if _, err := skills.Load(p.Skills); err != nil {
					errs.report("%s: skills: %w", filepath.Join(filepath.Dir(path), PeopleDir, p.Name, indexFile), err)
				}
			}
		}
	}
	return errors.Join(errs...)
}

type problems []error

func (p *problems) add(err error) {
	if err != nil {
		*p = append(*p, err)
	}
}

func (p *problems) report(format string, args ...any) {
	p.add(fmt.Errorf(format, args...))
}
