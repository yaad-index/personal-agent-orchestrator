package task

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"go.yaml.in/yaml/v3"

	"github.com/yaad-index/personal-agent-orchestrator/internal/metrics"
)

// ErrNotFound is a task id the store does not hold.
var ErrNotFound = errors.New("task not found")

// The folders the store starts with. The set is open (ADR-0036 point 6): any
// folder named like these may be used, and is made when first written to.
const (
	// FolderOpen holds the tasks in play.
	FolderOpen = "open"
	// FolderArchive holds tasks that are over.
	FolderArchive = "archive"
	// FolderTemplates holds tasks to copy from.
	FolderTemplates = "templates"
	// FolderRecurring holds tasks that re-queue themselves.
	FolderRecurring = "recurring"
)

var folderPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// ValidFolder reports whether name can be a folder: one lowercase word, so it
// can never name a path outside the store.
func ValidFolder(name string) bool { return folderPattern.MatchString(name) }

// Store keeps task files under Root, one folder per kind of task, one file per
// task named by its id.
type Store struct {
	migrated atomic.Bool
	Root     string
	// Transitions counts tasks entering a status; nil is
	// metrics.TaskTransitions (ADR-0156).
	Transitions *metrics.CounterVec

	mu sync.Mutex
	// statuses is each task's status as this run last wrote or found it, so
	// a write that changes it is counted once (ADR-0156).
	statuses map[string]Status
}

// Put writes t into folder, replacing any file of the same id in any folder,
// so a task is in exactly one folder. The write is whole or not at all.
func (s *Store) Put(folder string, t Task) error {
	if !ValidFolder(folder) {
		return fmt.Errorf("folder %q must be one lowercase word", folder)
	}
	if err := s.validate(t); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.putLocked(folder, t)
}

// create checks the active queue and writes under the same lock. Only new
// tasks compete for a target. Reports and other updates use Put directly.
func (s *Store) create(t Task, allowDuplicates bool) (string, error) {
	if allowDuplicates || t.Trigger == "" || t.TriggerTarget == "" {
		return "", s.Put(FolderOpen, t)
	}
	if err := s.validate(t); err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	open, err := s.readFolder(FolderOpen)
	if err != nil {
		return "", err
	}
	for _, entry := range open {
		old := entry.Task
		if old.Owner == t.Owner && old.Trigger == t.Trigger && old.TriggerTarget == t.TriggerTarget && !old.Status.Terminal() {
			return old.ID, nil
		}
	}
	return "", s.putLocked(FolderOpen, t)
}

func (s *Store) putLocked(folder string, t Task) error {
	prev, _, err := s.find(t.ID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	dir := filepath.Join(s.Root, folder)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	before, known := s.statuses[t.ID]
	if !known && prev != "" {
		if old, err := s.readTask(prev); err == nil {
			before, known = old.Status, true
		}
	}
	if err := writeYAML(filepath.Join(dir, t.ID+".yaml"), t); err != nil {
		return err
	}
	s.counted(folder, t, before, known)
	if prev != "" && filepath.Dir(prev) != dir {
		return os.Remove(prev)
	}
	return nil
}

// counted counts t entering its status, if it was not in it before: a new
// task in the open folder or the archive counts as entering its first status.
// Templates and recurring tasks are not work, and are not counted.
func (s *Store) counted(folder string, t Task, before Status, known bool) {
	if folder != FolderOpen && folder != FolderArchive {
		return
	}
	if s.statuses == nil {
		s.statuses = map[string]Status{}
	}
	s.statuses[t.ID] = t.Status
	if known && before == t.Status {
		return
	}
	c := s.Transitions
	if c == nil {
		c = metrics.TaskTransitions
	}
	c.Inc(string(t.Status))
}

// Get returns the task of that id and the folder it is in.
func (s *Store) Get(id string) (Task, string, error) {
	if !ValidID(id) {
		return Task{}, "", ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	path, folder, err := s.find(id)
	if err != nil {
		return Task{}, "", err
	}
	t, err := s.readTask(path)
	return t, folder, err
}

// Entry is a task and the folder it is in.
type Entry struct {
	Task   Task
	Folder string
}

// List returns every task in every folder, the newest first. A file that is
// not a valid task is skipped and reported in the error, beside the rest.
func (s *Store) List() ([]Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	folders, err := os.ReadDir(s.Root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Entry
	var errs []error
	for _, f := range folders {
		if !f.IsDir() || !ValidFolder(f.Name()) {
			continue
		}
		in, err := s.readFolder(f.Name())
		if err != nil {
			errs = append(errs, err)
		}
		out = append(out, in...)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Task.Created.Equal(out[j].Task.Created) {
			return out[i].Task.Created.After(out[j].Task.Created)
		}
		return out[i].Task.ID > out[j].Task.ID
	})
	return out, errors.Join(errs...)
}

// In returns the tasks in one folder, unsorted. It reads that folder alone, so
// a lookup among the open tasks does not read every task ever archived.
func (s *Store) In(folder string) ([]Entry, error) {
	if !ValidFolder(folder) {
		return nil, fmt.Errorf("folder %q must be one lowercase word", folder)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readFolder(folder)
}

// readFolder reads the tasks in folder, with s.mu held. A file that cannot be
// read is reported and skipped.
func (s *Store) readFolder(folder string) ([]Entry, error) {
	files, err := filepath.Glob(filepath.Join(s.Root, folder, "t-*.yaml"))
	if err != nil {
		return nil, err
	}
	var out []Entry
	var errs []error
	for _, p := range files {
		t, err := s.readTask(p)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		out = append(out, Entry{Task: t, Folder: folder})
	}
	return out, errors.Join(errs...)
}

// find returns the path and folder of the task of that id.
func (s *Store) find(id string) (string, string, error) {
	matches, err := filepath.Glob(filepath.Join(s.Root, "*", id+".yaml"))
	if err != nil {
		return "", "", err
	}
	var found []string
	for _, m := range matches {
		if ValidFolder(filepath.Base(filepath.Dir(m))) {
			found = append(found, m)
		}
	}
	switch len(found) {
	case 0:
		return "", "", ErrNotFound
	case 1:
		return found[0], filepath.Base(filepath.Dir(found[0])), nil
	default:
		return "", "", fmt.Errorf("task %s is in more than one folder: %s", id, strings.Join(found, ", "))
	}
}

func (s *Store) readTask(path string) (Task, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Task{}, err
	}
	var t Task
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&t); err != nil {
		return Task{}, fmt.Errorf("%s: %s", path, strings.TrimSpace(err.Error()))
	}
	if err := s.validate(t); err != nil {
		return Task{}, fmt.Errorf("%s: %w", path, err)
	}
	if want := strings.TrimSuffix(filepath.Base(path), ".yaml"); t.ID != want {
		return Task{}, fmt.Errorf("%s: holds task %s, not %s", path, t.ID, want)
	}
	return t, nil
}

// writeYAML stores v as YAML at path, mode 0600, through a temporary file
// renamed over it, so a reader sees the old file or the new one.
func writeYAML(path string, v any) error {
	b, err := yaml.Marshal(v)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func (s *Store) validate(t Task) error {
	if s.migrated.Load() {
		return t.Validate()
	}
	return t.ValidateForMigration()
}
