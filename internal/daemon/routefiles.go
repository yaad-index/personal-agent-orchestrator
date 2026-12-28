package daemon

import (
	"path/filepath"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/defaultagent"
)

// routeFiles starts each section from the old state file until the first
// successful managed edit. Disabled management retains the state file backend.
type routeFiles struct {
	state    string
	snapshot config.ManagedRoutes
	edit     func(func(*config.Managed)) error
}

func routingFiles(cfg *config.Config, path string, ld config.Loader) routeFiles {
	f := routeFiles{state: cfg.Orchestrator.StateDir}
	if cfg.ManagedRoutes != nil && path != "" {
		f.snapshot = *cfg.ManagedRoutes
		managed := cfg.Orchestrator.ManagedPath()
		f.edit = func(change func(*config.Managed)) error { return ld.EditManaged(path, managed, change) }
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
	return defaultagent.New("managed channel assignments", *d, func(next defaultagent.Document) error {
		return f.edit(func(m *config.Managed) { m.Routes.Assignments = &next })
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
	s.save = func(next map[string]savedStream) error {
		return f.edit(func(m *config.Managed) { m.Routes.Streams = &next })
	}
	return s, nil
}
