package codex

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
)

var runName = regexp.MustCompile(`^run-[0-9]+$`)

// LocateTranscript follows only the launch selected by prepare. A single
// interactive session owns one dated rollout. Never guess between threads.
func (Reader) LocateTranscript(dir string) (string, error) {
	current := filepath.Join(dir, "current")
	fi, err := os.Lstat(current)
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() || fi.Size() > 32 {
		return "", errors.New("invalid codex session binding")
	}
	id, err := os.ReadFile(current)
	if err != nil {
		return "", err
	}
	if !runName.Match(id) {
		return "", errors.New("invalid codex session binding")
	}
	run := filepath.Join(dir, string(id))
	fi, err = os.Lstat(run)
	if err != nil {
		return "", err
	}
	if !fi.IsDir() {
		return "", errors.New("invalid codex launch directory")
	}
	base := filepath.Join(run, "sessions")
	var found string
	err = filepath.WalkDir(base, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return errors.New("unexpected link in codex session")
		}
		match, _ := filepath.Match("rollout-*.jsonl", d.Name())
		if !match {
			return nil
		}
		if found != "" || !d.Type().IsRegular() {
			return errors.New("ambiguous codex session transcript")
		}
		found = path
		return nil
	})
	if err != nil {
		return "", err
	}
	if found == "" {
		return "", os.ErrNotExist
	}
	return found, nil
}
