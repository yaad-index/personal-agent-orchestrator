package codex

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

func usesServiceLogin(p core.Profile) bool {
	return p.LoginOwner != "" && p.LoginOwner == p.User && p.Account != "" && backend.ValidWorkspaceID(p.WorkspaceID) && subscription(p)
}

func loginHome(p core.Profile) (string, error) {
	if p.LoginOwner == "" {
		return filepath.Join(p.Transcript.Path, "live"), nil
	}
	if !usesServiceLogin(p) {
		return "", errors.New("service login requires a named ChatGPT workspace belonging to login_owner")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(home) {
		return "", errors.New("service login requires an absolute home directory")
	}
	return filepath.Join(home, ".codex"), nil
}

// Only Codex reads and rotates the credential. Link the one expected file
// without copying tokens or replacing an existing agent login. Readiness
// checks must never repair a missing or substituted link.
func checkProfileLogin(p core.Profile, prepare bool) error {
	dir, err := loginHome(p)
	if err != nil {
		return err
	}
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
