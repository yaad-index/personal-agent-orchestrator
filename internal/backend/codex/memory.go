package codex

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/statefile"
	"github.com/yaad-index/personal-agent-orchestrator/internal/workfile"
)

// Codex extracts memories from idle threads on a later startup. Its database
// refers to rollouts by path. Keep those paths stable within one memory scope,
// but exclude earlier launches from PAO's conversation selection.
type memoryIndex struct {
	Scope string
	Prior map[string]bool
}

const indexName = "memory-index.json"

func readMemoryIndex(dir string) (memoryIndex, error) {
	var m memoryIndex
	b, err := readSetting(filepath.Join(dir, indexName))
	if errors.Is(err, os.ErrNotExist) {
		if _, statErr := os.Lstat(filepath.Join(dir, "live", "memory-state")); !errors.Is(statErr, os.ErrNotExist) {
			return m, errors.New("missing Codex memory index")
		}
		return m, nil
	}
	if err != nil {
		return m, err
	}
	err = json.Unmarshal(b, &m)
	if err == nil && m.Prior == nil {
		return m, errors.New("invalid Codex memory index")
	}
	return m, err
}

func memoryScope(p core.Profile, l backend.Launch) string {
	// The same guest path can name a different backing folder after a tag change.
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join([]string{ownerID(p), l.Memory, l.MemorySource}, "\x00"))))
}

// CheckMemoryMount refuses disposable workers until Codex can complete
// extraction from the current thread before the private home goes away.
func (Adapter) CheckMemoryMount(p core.Profile) error {
	if p.Provisioned {
		return errors.New("codex read-only profiles do not support memory mounts")
	}
	return nil
}

// A shared folder is reached through the existing revocable mount only.
// Do not expose the host source to the command or grant another bind. Every
// agent is sandboxed, whatever its mode, but one set unconfined, which has no
// mount to reach it through (ADR-0130 point 3).
func checkMemoryTarget(p core.Profile, l backend.Launch) error {
	if l.Memory == "" && l.MemorySource == "" {
		return nil
	}
	if err := (Adapter{}).CheckMemoryMount(p); err != nil {
		return err
	}
	rel, err := filepath.Rel(p.Workdir, l.Memory)
	if p.Unconfined || err != nil || !filepath.IsLocal(rel) || rel == "." || filepath.Clean(l.Memory) != l.Memory || !filepath.IsAbs(l.MemorySource) || strings.ContainsAny(l.Memory, "\n\r\x00") {
		return errors.New("codex memory requires a writable tag mount inside the agent workdir")
	}
	return checkMemorySource(l.MemorySource)
}

// Native memory runs with the CLI's access. Refuse substituted paths before
// letting it consume or update a previously populated memory tree.
func checkMemorySource(root string) error {
	for at := root; ; at = filepath.Dir(at) {
		info, err := os.Lstat(at)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("invalid Codex memory directory %q", at)
		}
		real, err := filepath.EvalSymlinks(at)
		if err != nil || real != at {
			return fmt.Errorf("linked Codex memory directory %q", at)
		}
		if at != root {
			return nil
		}
		return checkMemoryTree(root)
	}
}

// The profile already validates its private parents and permits a home alias.
func checkMemoryTree(root string) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if path == root && errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if path == root || !info.Mode().IsRegular() || workfile.Links(info) != 1 {
			return fmt.Errorf("unsafe Codex memory file %q", path)
		}
		return nil
	})
}

// A memory mount enables native memory for its lifetime (ADR-0116).
// The explicit option also enables private memory without a mount.
func memoryEnabled(p core.Profile, l backend.Launch) bool {
	return l.Memory != "" || strings.Contains(p.Startup.Command, memoryOption)
}

func memoryMatches(p core.Profile, l backend.Launch) bool {
	dir := p.Transcript.Path
	m, err := readMemoryIndex(dir)
	if err != nil || checkMemoryTarget(p, l) != nil {
		return false
	}
	enabled := memoryEnabled(p, l)
	if enabled != (m.Scope != "") || enabled && m.Scope != memoryScope(p, l) {
		return false
	}
	path := filepath.Join(dir, "live", "memories")
	if l.Memory != "" {
		target, err := os.Readlink(path)
		return m.Scope != "" && err == nil && target == l.Memory
	}
	info, err := os.Lstat(path)
	return errors.Is(err, os.ErrNotExist) || err == nil && info.IsDir()
}

func prepareMemory(dir, scope string, l backend.Launch) error {
	old, err := readMemoryIndex(dir)
	if err != nil {
		return err
	}
	home := filepath.Join(dir, "live")
	path := filepath.Join(home, "memories")
	private := filepath.Join(dir, "private-memories")
	sessions := filepath.Join(home, "sessions")
	next := memoryIndex{Scope: scope, Prior: map[string]bool{}}
	archive := scope == "" || old.Scope != scope
	if !archive {
		// If PAO could not attribute the previous conversation, do not
		// make it available for extraction on a recovery restart.
		_, scanErr := scanRollout(dir)
		archive = errors.Is(scanErr, errAmbiguousRollout)
	}
	if archive {
		if err := archiveMemoryState(dir, home); err != nil {
			return err
		}
	} else {
		if err := checkMemoryTree(filepath.Join(home, "memory-state")); err != nil {
			return err
		}
		if err := next.excludePrior(sessions); err != nil {
			return err
		}
	}
	info, err := os.Lstat(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil && info.Mode()&os.ModeSymlink != 0 {
		if err := os.Remove(path); err != nil {
			return err
		}
	} else if err == nil && !info.IsDir() {
		return errors.New("invalid Codex memory path")
	} else if err == nil && l.Memory != "" {
		if err := os.Rename(path, private); err != nil {
			return err
		}
	}
	if l.Memory != "" {
		if err := os.Symlink(l.Memory, path); err != nil {
			return err
		}
	} else {
		if _, err := os.Lstat(private); err == nil {
			if err := checkMemoryTree(private); err != nil {
				return err
			}
			if err := os.Rename(private, path); err != nil {
				return err
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := checkMemoryTree(path); err != nil {
			return err
		}
	}
	return statefile.Write(filepath.Join(dir, indexName), next)
}

func archiveMemoryState(dir, home string) error {
	// Never let a new tag extract private turns, or consolidate another
	// folder's raw memories from the native database.
	var archive string
	for _, name := range []string{"sessions", "memory-state"} {
		src := filepath.Join(home, name)
		info, err := os.Lstat(src)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("invalid codex %s directory", name)
		}
		if archive == "" {
			archive, err = os.MkdirTemp(dir, "history-")
			if err != nil {
				return err
			}
		}
		if err := os.Rename(src, filepath.Join(archive, name)); err != nil {
			return err
		}
	}
	return nil
}

func (next memoryIndex) excludePrior(sessions string) error {
	return filepath.WalkDir(sessions, func(path string, d fs.DirEntry, err error) error {
		if path == sessions && errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return errors.New("unexpected file in codex sessions")
		}
		if ok, _ := filepath.Match("rollout-*.jsonl", d.Name()); ok {
			next.Prior[path] = true
		}
		return nil
	})
}
