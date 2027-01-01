package daemon

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"sync"

	"go.yaml.in/yaml/v3"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/defaultagent"
)

// routeFiles starts each section from the old state file until the first
// successful managed edit. Disabled management retains the state file backend.
type routeFiles struct {
	state    string
	snapshot config.ManagedRoutes
	edit     func(func(*config.Managed) error) error
}

func routingFiles(cfg *config.Config, path string, ld config.Loader) routeFiles {
	f := routeFiles{state: cfg.Orchestrator.StateDir}
	if cfg.ManagedRoutes != nil && path != "" {
		f.snapshot = *cfg.ManagedRoutes
		managed := cfg.Orchestrator.ManagedPath()
		f.edit = func(change func(*config.Managed) error) error { return ld.EditManaged(path, managed, change) }
	}
	return f
}

func (f routeFiles) defaults() (*defaultagent.Store, error) {
	path := filepath.Join(f.state, defaultsFile)
	d := f.snapshot.Assignments
	if d == nil {
		old, err := defaultagent.Open(path)
		if err != nil || f.edit == nil {
			return old, err
		}
		doc := old.Document()
		d = &doc
	}
	save := saveSection(f.edit, "assignments", f.snapshot.Assignments, func(m *config.Managed) **defaultagent.Document { return &m.Routes.Assignments })
	return defaultagent.New("managed channel assignments", *d, func(next defaultagent.Document) error {
		return save(next)
	})
}

func (f routeFiles) streams() (*savedStreams, error) {
	s := &savedStreams{}
	if f.snapshot.Streams != nil {
		s.m = *f.snapshot.Streams
	} else {
		var err error
		s, err = loadSavedStreams(filepath.Join(f.state, "streams.json"))
		if err != nil || f.edit == nil {
			return s, err
		}
	}
	s.save = saveSection(f.edit, "streams", f.snapshot.Streams, func(m *config.Managed) **map[string]config.StreamRoute { return &m.Routes.Streams })
	return s, nil
}

// ErrRoutesChanged refuses a route change made to a routes section of the
// managed file that changed since pao read it, by a sync or by hand: pao
// works from the routes it read at start, and writing them back would undo
// that change.
var ErrRoutesChanged = errors.New("changed in the managed file since pao read it (by a sync or by hand), so the change was not made: start pao again to take the new routes, then make it again")

// saveSection is the save of one routes section of the managed file, named
// name: it replaces the section with next only while the file still holds
// what pao last read there (base) or last wrote, and refuses otherwise.
func saveSection[T any](edit func(func(*config.Managed) error) error, name string, base *T, field func(*config.Managed) **T) func(T) error {
	var mu sync.Mutex
	return func(next T) error {
		mu.Lock()
		defer mu.Unlock()
		err := edit(func(m *config.Managed) error {
			same, err := sameSection(*field(m), base)
			if err != nil {
				return err
			}
			if !same {
				return fmt.Errorf("routes.%s %w", name, ErrRoutesChanged)
			}
			*field(m) = &next
			return nil
		})
		if err == nil {
			base = &next
		}
		return err
	}
}

// sameSection reports whether a and b, two values of a routes section, are
// written the same in the managed file: compared as encoded, as an empty
// section read back is not the nil one written.
func sameSection[T any](a, b *T) (bool, error) {
	x, err := yaml.Marshal(a)
	if err != nil {
		return false, err
	}
	y, err := yaml.Marshal(b)
	if err != nil {
		return false, err
	}
	return bytes.Equal(x, y), nil
}
