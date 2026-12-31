package trigger

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/statefile"
)

// ErrNotFound is a trigger the store does not hold.
var ErrNotFound = errors.New("no such trigger")

// Store keeps one file per trigger, named by the trigger, in Dir. It is pao's
// own (ADR-0060 point 7). The caller serializes access, including Get, which
// may initialize runtime state or update the schedule clock.
type Store struct {
	migrated atomic.Bool
	Dir      string
	Live     *config.Live
	mu       sync.Mutex
}

func (s *Store) path(name string) (string, error) {
	if !namePattern.MatchString(name) {
		return "", fmt.Errorf("%w: %q", ErrNotFound, name)
	}
	return filepath.Join(s.Dir, name+".json"), nil
}

// Get reads one trigger.
func (s *Store) Get(name string) (Trigger, error) {
	t, err := s.read(name)
	if err == nil && s.migrated.Load() {
		err = t.Validate()
	}
	return t, err
}
func (s *Store) read(name string) (Trigger, error) {
	p, err := s.path(name)
	if err != nil {
		return Trigger{}, err
	}
	if s.Live != nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.configured(name, p)
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return Trigger{}, fmt.Errorf("%w: %q", ErrNotFound, name)
	}
	if err != nil {
		return Trigger{}, err
	}
	var t Trigger
	if err := json.Unmarshal(b, &t); err != nil {
		return Trigger{}, fmt.Errorf("trigger %q: %w", name, err)
	}
	if r := staleSource(b); r != "" {
		return Trigger{}, fmt.Errorf("trigger %q: names source %q: %s", name, r, config.LegacyLaunchRemoved)
	}
	return t, nil
}

// staleSource is the source a stored trigger still names, at its top level or
// in its task, or empty. Sources were removed (ADR 0136), so such a trigger is
// refused with a diagnostic rather than loaded with its source dropped.
func staleSource(b []byte) string {
	var probe struct {
		Source string `json:"recipe"`
		Task   struct {
			Source string `json:"recipe"`
		} `json:"task"`
	}
	if json.Unmarshal(b, &probe) != nil {
		return ""
	}
	return cmp.Or(probe.Task.Source, probe.Source)
}

// List reads every trigger, by name. A file that cannot be read is reported in
// the error, and the others are still returned.
func (s *Store) List() ([]Trigger, error) {
	var files []string
	var err error
	if s.Live != nil {
		for _, name := range slices.Sorted(maps.Keys(s.Live.Current().TriggerFiles)) {
			files = append(files, name+".json")
		}
	} else {
		files, err = filepath.Glob(filepath.Join(s.Dir, "*.json"))
	}
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	var out []Trigger
	var errs []error
	for _, f := range files {
		t, err := s.Get(strings.TrimSuffix(filepath.Base(f), ".json"))
		if err != nil {
			errs = append(errs, err)
			continue
		}
		out = append(out, t)
	}
	return out, errors.Join(errs...)
}

// Put writes t whole, after checking it is a whole trigger.
func (s *Store) Put(t Trigger) error {
	if s.migrated.Load() {
		if err := t.authority().Validate(); err != nil {
			return err
		}
	}
	if err := t.validateDefinition(); err != nil {
		return err
	}
	p, err := s.path(t.Name)
	if err != nil {
		return err
	}
	if s.Live != nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.save(p, t)
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	return statefile.Write(p, t)
}

// Delete removes a trigger. The tasks it fired are left as they are.
func (s *Store) Delete(name string) error {
	p, err := s.path(name)
	if err != nil {
		return err
	}
	if err := os.Remove(p); errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: %q", ErrNotFound, name)
	} else if err != nil {
		return err
	}
	return nil
}
