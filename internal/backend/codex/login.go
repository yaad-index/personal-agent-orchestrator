package codex

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// TranscriptDir is anchored at the service home by CheckProfile.
func loginHome(p core.Profile) string {
	if p.LoginOwner == "" {
		return filepath.Join(p.Transcript.Path, "live")
	}
	return filepath.Join(filepath.Dir(filepath.Dir(p.Transcript.Path)), ".codex")
}

// Only Codex reads and rotates the credential. Link the one expected file
// without copying tokens or replacing an existing agent login. Readiness
// checks must never repair a missing or substituted link.
func checkProfileLogin(p core.Profile, prepare bool) error {
	dir := loginHome(p)
	if p.LoginOwner == "" {
		return checkLoginFile(dir)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm()&0022 != 0 {
		return errors.New("expected a service-owned Codex login directory without group or public write access")
	}
	if err := checkLoginFile(dir); err != nil {
		return err
	}
	target := filepath.Join(dir, "auth.json")
	link := filepath.Join(p.Transcript.Path, "live", "auth.json")
	if prepare {
		if err := os.Symlink(target, link); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
	}
	got, err := os.Readlink(link)
	if err != nil || got != target {
		return errors.New("expected a link to the service Codex login; refusing to replace an existing agent login")
	}
	return nil
}
