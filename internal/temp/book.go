package temp

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"sync"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/statefile"
)

// Record is what pao keeps of a temporary agent while it exists, so that a
// restart takes it back as it was (ADR-0093): its profile as it was built, and
// what pao tracks of it beyond the profile.
type Record struct {
	// Cleanup marks an ended session. Keep its ownership proof until the
	// private backend state is gone, without ever adopting it again.
	Cleanup     bool              `json:"cleanup,omitempty"`
	WorkspaceID string            `json:"workspace_id,omitempty"`
	LoginOwner  string            `json:"login_owner,omitempty"`
	Profile     core.Profile      `json:"profile"`
	Info        registry.TempInfo `json:"info"`
}

// Book keeps the records of the node's temporary agents in one file in pao's
// state, readable by the node user alone. A nil Book keeps nothing, so no
// temporary agent outlives a restart.
type Book struct {
	path string
	mu   sync.Mutex
	m    map[string]Record
}

// LoadBook reads the records kept at path. A missing file is none.
func LoadBook(path string) (*Book, error) {
	b := &Book{path: path, m: map[string]Record{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return b, nil
	}
	if err != nil {
		return nil, fmt.Errorf("temporary agents: %w", err)
	}
	if err := json.Unmarshal(data, &b.m); err != nil {
		return nil, fmt.Errorf("temporary agents: %s: %w", path, err)
	}
	// Retired records cannot be adopted safely. The old runtime owns
	// their private state and must finish harvesting before cutover.
	for name, rec := range b.m {
		if rec.Profile.Provisioned && rec.Info.Profile == "" {
			return nil, fmt.Errorf("temporary agent %q uses a retired launch format: finish and harvest it with the previous version before upgrading", name)
		}
	}
	if b.m == nil {
		b.m = map[string]Record{}
	}
	return b, nil
}

// put keeps r under its agent's name. On an error nothing is changed, on disk
// or here.
func (b *Book) put(r Record) error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.putLocked(r)
}

func (b *Book) putLocked(r Record) error {
	r.Profile.Tags = slices.Clone(r.Profile.Tags)
	next := maps.Clone(b.m)
	next[r.Profile.Name] = r
	if err := statefile.Write(b.path, next); err != nil {
		return fmt.Errorf("keep the record of temporary agent %q: %w", r.Profile.Name, err)
	}
	b.m = next
	return nil
}

// retag changes the tags kept for name, if it has a record.
func (b *Book) retag(name string, tags []string) error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	r, ok := b.m[name]
	if !ok {
		return nil
	}
	r.Profile.Tags = tags
	return b.putLocked(r)
}

// remode keeps name's new permission mode in its record. On an error
// nothing is changed.
func (b *Book) remode(name string, mode core.Mode) error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	r, ok := b.m[name]
	if !ok {
		return nil
	}
	r.Profile.Mode = mode
	return b.putLocked(r)
}

// drop forgets name's record. On an error nothing is changed.
func (b *Book) drop(name string) error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.m[name]; !ok {
		return nil
	}
	next := maps.Clone(b.m)
	delete(next, name)
	if err := statefile.Write(b.path, next); err != nil {
		return fmt.Errorf("drop the record of temporary agent %q: %w", name, err)
	}
	b.m = next
	return nil
}

// names are the agents that have a record, in no order.
func (b *Book) names() []string {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Collect(maps.Keys(b.m))
}

// get is name's record.
func (b *Book) get(name string) (Record, bool) {
	if b == nil {
		return Record{}, false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	r, ok := b.m[name]
	return r, ok
}
