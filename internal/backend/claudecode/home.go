package claudecode

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// envConfigDir is the variable Claude Code keeps its state under in place of
// ~/.claude and ~/.claude.json.
const envConfigDir = "CLAUDE_CONFIG_DIR"

// ConfigDir is agent p's own Claude Code home: its history, settings, caches
// and transcripts, under home. It is the agent's by its name, which no other
// agent on the node has, and its workdir, so no two agents share one.
func ConfigDir(home string, p core.Profile) string {
	id := sha256.Sum256([]byte(p.Name + "\x00" + filepath.Clean(p.Workdir)))
	return filepath.Join(home, ".pao.claude", fmt.Sprintf("%x", id))
}

// firstRun is what a new home starts with: Claude Code asks how it should
// look on a first run, which no agent can answer.
const firstRun = `{"hasCompletedOnboarding":true}` + "\n"

// userFiles are the user's own Claude Code files an agent's home can show.
var userFiles = []string{"settings.json", "plugins", "skills", "commands", "CLAUDE.md"}

var _ backend.HarnessHomer = Adapter{}

// HarnessHome implements backend.HarnessHomer. What p inherits of the user's
// own Claude Code files is shown in its home, those that are there.
func (Adapter) HarnessHome(p core.Profile, home string) (backend.HarnessHome, error) {
	if !filepath.IsAbs(home) {
		return backend.HarnessHome{}, errors.New("no home directory to give the agent its own Claude Code home under")
	}
	if !filepath.IsAbs(p.Workdir) {
		return backend.HarnessHome{}, fmt.Errorf("agent %q has no absolute workdir: %s", p.Name, needsWorkdir)
	}
	inherits, err := backend.Inherits(p)
	if err != nil {
		return backend.HarnessHome{}, err
	}
	dir := ConfigDir(home, p)
	for _, d := range []string{filepath.Dir(dir), dir} {
		if err := os.Mkdir(d, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return backend.HarnessHome{}, err
		}
	}
	f, err := os.OpenFile(filepath.Join(dir, ".claude.json"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	switch {
	case err == nil:
		_, err = f.WriteString(firstRun)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return backend.HarnessHome{}, err
		}
	case !errors.Is(err, fs.ErrExist):
		return backend.HarnessHome{}, err
	}
	user := filepath.Join(home, ".claude")
	var managed []string
	for _, n := range userFiles {
		managed = append(managed, filepath.Join(dir, n))
	}
	var names []string
	if inherits[backend.Settings] {
		names = append(names, "settings.json", "plugins")
	}
	if inherits[backend.Skills] {
		names = append(names, "skills", "commands")
	}
	if inherits[backend.Instructions] {
		names = append(names, "CLAUDE.md")
	}
	var shown []backend.Shown
	for _, n := range names {
		from := filepath.Join(user, n)
		if _, err := os.Stat(from); err == nil {
			shown = append(shown, backend.Shown{From: from, At: filepath.Join(dir, n)})
		} else if !errors.Is(err, fs.ErrNotExist) {
			return backend.HarnessHome{}, err
		}
	}
	return backend.HarnessHome{Dir: dir, Env: []string{envConfigDir + "=" + dir}, Shown: shown, Managed: managed}, nil
}

var _ backend.ProfileChecker = Adapter{}

// CheckProfile implements backend.ProfileChecker. Claude Code keeps the
// user's own MCP servers in ~/.claude.json, among the rest of its state, which
// an agent's own home does not share; and an agent's transcripts are in its own
// home, never under the user's ~/.claude.
func (Adapter) CheckProfile(p core.Profile) error {
	inherits, err := backend.Inherits(p)
	if err != nil {
		return err
	}
	if inherits[backend.MCP] {
		return errors.New("inherit: mcp: Claude Code keeps the user's own MCP servers with the rest of its state, which an agent's own home does not share: name the servers in pao's config instead")
	}
	if p.Name == "" {
		return nil
	}
	if p.Transcript.Path != "" {
		if home, err := os.UserHomeDir(); err == nil {
			users := filepath.Join(home, ".claude", "projects")
			if rel, err := filepath.Rel(users, filepath.Clean(p.Transcript.Path)); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return fmt.Errorf("transcript.path %q is in the user's own Claude Code home, where an agent's transcripts no longer go: remove transcript.path, and set workdir if it has none", p.Transcript.Path)
			}
		}
	}
	return nil
}

var _ backend.ProfileNoter = Adapter{}

// ProfileNote implements backend.ProfileNoter. An agent with no working
// directory has its transcripts where pao cannot find them in its own home, so
// it is not started.
func (Adapter) ProfileNote(p core.Profile) string {
	if p.Name == "" || p.Workdir != "" {
		return ""
	}
	return "it has no workdir, so it is not started: its transcripts are found in its own Claude Code home by its working directory: " + needsWorkdir
}

// needsWorkdir is what to do for a Claude Code agent with no working directory.
const needsWorkdir = "set workdir, or leave out both workdir and transcript.path for a home pao assigns it"
