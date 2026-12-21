package codex

import (
	"errors"
	"os"
	"path/filepath"
)

// LocateTranscript follows only the launch selected by prepare. A single
// interactive session owns one dated rollout. Never guess between threads.
func (Reader) LocateTranscript(dir string) (string, error) {
	if err := privateDirs(dir); err != nil {
		return "", err
	}
	base := filepath.Join(dir, "live", "sessions")
	var found string
	err := filepath.WalkDir(base, func(path string, d os.DirEntry, err error) error {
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
