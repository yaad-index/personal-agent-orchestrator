package migrate

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/trigger"
)

const (
	backupFile = "backup.json"
	mapFile    = "conversion-map.json"
)

// backup says what a migration changed, so Rollback can undo it.
type backup struct {
	Time time.Time `json:"time"`
	// Files are the files the migration rewrote, each with where its original
	// is kept.
	Files []backedFile `json:"files"`
	// Created are the profile files the migration made.
	Created []string `json:"created"`
	// RecipesDir was moved to RecipesMoved, if it was there.
	RecipesDir   string `json:"recipes_dir,omitempty"`
	RecipesMoved string `json:"recipes_moved,omitempty"`
}

type backedFile struct {
	Path string `json:"path"`
	Copy string `json:"copy"`
}

// apply switches the node over, once: it keeps the originals, then writes the
// profiles, the rewrites, the indexed harvests and the config, and last takes
// the recipes directory out of use. Any failure puts back what was kept.
func (p *plan) apply() (err error) {
	state := p.cfg.Orchestrator.StateDir
	now := p.opts.Now().UTC()
	dir, err := newBackupDir(filepath.Join(state, "migration"), now)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(dir, "files"), 0o700); err != nil {
		return err
	}
	b := &backup{Time: now}
	save := func() error { return writeJSON(filepath.Join(dir, backupFile), b) }
	// the conversion map is kept with the backup, not in runtime use
	if err := writeJSON(filepath.Join(dir, mapFile), p.byRecipe); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			if rerr := rollback(dir); rerr != nil {
				err = errors.Join(err, fmt.Errorf("rollback from %s: %w", dir, rerr))
			}
		}
	}()
	keep := func(path string) error {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		cp := fmt.Sprintf("files/%d", len(b.Files))
		if err := writeWhole(filepath.Join(dir, cp), data); err != nil {
			return err
		}
		b.Files = append(b.Files, backedFile{Path: path, Copy: cp})
		return nil
	}
	cfgPath := p.opts.Config
	cfgText, _ := os.ReadFile(cfgPath)
	newCfg, _, found, derr := config.DropRecipesDir(cfgText)
	if derr != nil {
		return derr
	}
	if found {
		if err := keep(cfgPath); err != nil {
			return err
		}
	}
	for _, t := range p.triggers {
		if err := keep(filepath.Join(state, "triggers", t.Name+".json")); err != nil {
			return err
		}
	}
	for _, e := range p.tasks {
		path, err := taskPath(state, e)
		if err != nil {
			return err
		}
		if err := keep(path); err != nil {
			return err
		}
	}
	for _, m := range p.manifest {
		if err := keep(m.path); err != nil {
			return err
		}
	}
	// the profiles first, none over a file that is there
	for _, w := range p.creates {
		if _, err := os.Stat(w.path); err == nil {
			return fmt.Errorf("%s appeared since the plan was made; run it again", w.path)
		}
		b.Created = append(b.Created, w.path)
		if err := save(); err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(w.path), 0o755); err != nil {
			return err
		}
		if err := writeWhole(w.path, w.data); err != nil {
			return err
		}
	}
	if err := save(); err != nil {
		return err
	}
	ts := &trigger.Store{Dir: filepath.Join(state, "triggers")}
	for _, t := range p.triggers {
		if err := ts.Put(t); err != nil {
			return err
		}
	}
	tk := &task.Store{Root: filepath.Join(state, "tasks")}
	for _, e := range p.tasks {
		if err := tk.Put(e.Folder, e.Task); err != nil {
			return err
		}
	}
	for _, m := range p.manifest {
		if err := writeWhole(m.path, m.data); err != nil {
			return err
		}
	}
	if found {
		if err := writeWhole(cfgPath, newCfg); err != nil {
			return err
		}
	}
	// the recipes directory goes last: nothing reads it from here on
	if _, serr := os.Stat(p.recDir); serr == nil {
		moved := filepath.Join(dir, "recipes")
		b.RecipesDir, b.RecipesMoved = p.recDir, moved
		if err := save(); err != nil {
			return err
		}
		if err := os.Rename(p.recDir, moved); err != nil {
			return fmt.Errorf("take the recipes directory out of use: %w", err)
		}
	}
	if err := save(); err != nil {
		return err
	}
	p.rep.Backup, p.rep.Applied = dir, true
	return nil
}

// taskPath is where the store keeps a task.
func taskPath(state string, e task.Entry) (string, error) {
	return filepath.Join(state, "tasks", e.Folder, e.Task.ID+".yaml"), nil
}

// Rollback puts a node back as the backup at dir kept it: the originals
// restored, the profiles the migration made removed and the recipes directory
// returned.
func Rollback(dir string) error { return rollback(dir) }

func rollback(dir string) error {
	data, err := os.ReadFile(filepath.Join(dir, backupFile))
	if err != nil {
		return err
	}
	var b backup
	if err := json.Unmarshal(data, &b); err != nil {
		return fmt.Errorf("%s: %w", filepath.Join(dir, backupFile), err)
	}
	var errs []error
	if b.RecipesMoved != "" {
		if _, err := os.Stat(b.RecipesMoved); err == nil {
			if _, err := os.Stat(b.RecipesDir); err == nil {
				errs = append(errs, fmt.Errorf("%s exists; recipes left in %s", b.RecipesDir, b.RecipesMoved))
			} else if err := os.Rename(b.RecipesMoved, b.RecipesDir); err != nil {
				errs = append(errs, err)
			}
		}
	}
	for _, f := range b.Files {
		orig, err := os.ReadFile(filepath.Join(dir, f.Copy))
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if err := writeWhole(f.Path, orig); err != nil {
			errs = append(errs, err)
		}
	}
	for _, c := range b.Created {
		if err := os.Remove(c); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeWhole(path, append(data, '\n'))
}

// writeWhole writes data to path whole or not at all.
func writeWhole(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// newBackupDir reserves a backup directory no earlier run has used, so a
// second run in the same second never replaces the first one's backup.
func newBackupDir(parent string, now time.Time) (string, error) {
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return "", err
	}
	base := filepath.Join(parent, "recipes-"+now.Format("20060102T150405Z"))
	for i := 0; i < 1000; i++ {
		dir := base
		if i > 0 {
			dir = fmt.Sprintf("%s-%d", base, i)
		}
		err := os.Mkdir(dir, 0o700)
		if err == nil {
			return dir, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", err
		}
	}
	return "", fmt.Errorf("no free backup directory under %s", parent)
}
