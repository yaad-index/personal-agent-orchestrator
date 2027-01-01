package codex

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/workfile"
)

// Keep the PAO user in the durable claim. A tmux label only protects a
// surviving pane. An explicit workdir can be reused after the pane exits.
func ownerID(p core.Profile) string {
	return fmt.Sprintf("%s\nuser=%q", legacyOwnerID(p), p.User)
}

func legacyOwnerID(p core.Profile) string {
	if p.WorkspaceID == "" {
		return p.Name
	}
	return p.Name + "\n" + p.Account + "\n" + p.WorkspaceID
}

func checkOwner(p core.Profile) error {
	owner, err := readSetting(filepath.Join(p.Transcript.Path, "owner"))
	if err != nil {
		return err
	}
	// Older claims have no PAO user. Never silently assign them to the
	// first profile to open them after an upgrade.
	if string(owner) != ownerID(p) {
		return errors.New("codex workspace belongs to a different agent, user or account; use a fresh workdir")
	}
	return nil
}

// CheckProfile runs on both templates and resolved instances. Resolve the
// directory here, before any follower can read another session's transcript.
func (a Adapter) CheckProfile(p core.Profile) error {
	if p.Transcript.Format != Name {
		return errors.New("codex requires transcript.format: codex")
	}
	if !p.ProvisionedLogin || !subscription(p) || p.Account == "" || strings.Contains(p.Startup.Command, memoryOption) {
		return errors.New("codex profiles require share_login, a named ChatGPT account and a confined profile without memories")
	}
	// Profile validation precedes assignment of the launcher's user. No
	// session may bind or start until that identity has been resolved.
	if p.User == "" {
		_, err := toolOverrides(p)
		return err
	}
	if !usesServiceLogin(p) {
		return errors.New("codex profile requires a workspace matching login_owner")
	}
	if p.WorkspaceID != "" && (!subscription(p) || p.Account == "" || !backend.ValidWorkspaceID(p.WorkspaceID)) {
		return errors.New("workspace_id requires a named ChatGPT subscription account with a lowercase UUID")
	}
	if subscription(p) && p.Account != "" && p.WorkspaceID == "" {
		return fmt.Errorf("ChatGPT account %q requires workspace_id", p.Account)
	}
	if _, err := toolOverrides(p); err != nil {
		return err
	}
	if p.LoginOwner != "" && (p.WorkspaceID == "" || (p.Name != "" && p.User != p.LoginOwner)) {
		return errors.New("shared Codex login requires workspace_id and an agent belonging to login_owner")
	}
	if p.Name == "" {
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if !filepath.IsAbs(p.Workdir) || filepath.Clean(p.Workdir) != p.Workdir {
		return errors.New("codex requires a clean absolute workdir")
	}
	dir := a.TranscriptDir(home, p)
	if p.Transcript.Path != dir {
		return fmt.Errorf("codex requires transcript.path %q for workdir %q", dir, p.Workdir)
	}
	if err := privateDirs(dir); err != nil {
		return err
	}
	err = checkOwner(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// checkSession runs before binding a transcript and again at adoption.
// A profile may be drafted before its directory exists. A live session
// with shell or patch access needs a separate, canonical workspace.
func (a Adapter) checkSession(p core.Profile) error {
	if err := a.CheckProfile(p); err != nil {
		return err
	}
	if !usesServiceLogin(p) {
		return errors.New("profile login is unresolved")
	}
	if !edits(p) && !shellEnabled(p) && p.LoginOwner == "" {
		return nil
	}
	dir, err := filepath.EvalSymlinks(p.Workdir)
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	home, err = filepath.EvalSymlinks(home)
	if err != nil {
		return err
	}
	shared := filepath.Join(home, ".codex")
	if p.LoginOwner != "" && overlaps(dir, shared) {
		return errors.New("codex workdir overlaps the service login directory")
	}
	private := filepath.Join(home, ".pao.codex")
	if dir != p.Workdir || dir == "/" || overlaps(dir, private) {
		return errors.New("codex patches and shell commands require a dedicated canonical workdir separate from private Codex state")
	}
	// A writable shell may also write the agent's temp folder, where its
	// TMPDIR points (#1153), so that folder gets the same separation. A
	// restart may have lost the folder: BindTranscript makes it again once
	// this check passed, so its path is judged through what exists of it.
	if writesTemp(p) {
		tmp, err := canonical(p.TempDir)
		if err != nil {
			return err
		}
		if tmp != p.TempDir || tmp == "/" || overlaps(tmp, private) || (p.LoginOwner != "" && overlaps(tmp, shared)) {
			return errors.New("codex shell commands require a dedicated canonical temp folder separate from private Codex state")
		}
	}
	return nil
}

// writesTemp reports whether the agent's shell may write its temp folder.
func writesTemp(p core.Profile) bool {
	return p.TempDir != "" && edits(p) && shellEnabled(p)
}

// canonical resolves the symlinks in an absolute path of which only a
// leading part may exist: the deepest existing ancestor is resolved and the
// missing rest, which holds no symlink yet, is joined back onto it.
func canonical(path string) (string, error) {
	rest := ""
	for dir := path; ; dir = filepath.Dir(dir) {
		real, err := filepath.EvalSymlinks(dir)
		if err == nil {
			return filepath.Join(real, rest), nil
		}
		if !errors.Is(err, os.ErrNotExist) || dir == filepath.Dir(dir) {
			return "", err
		}
		rest = filepath.Join(filepath.Base(dir), rest)
	}
}

// overlaps reports whether one of two canonical paths is, or holds, the other.
func overlaps(a, b string) bool {
	return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

// SessionBinds exposes the agent home and any opted-in service login. The
// generated gate definition must remain read-only inside the namespace.
func (Adapter) SessionBinds(p core.Profile, userHome string) ([]string, []string) {
	home := filepath.Join(p.Transcript.Path, "live")
	ro := []string{filepath.Join(home, "hooks.json")}
	if path, err := homeExecutable(userHome); err == nil && path != "" && inHome(userHome, path) {
		ro = append(ro, path, codeHost(path))
	}
	rw := []string{home}
	if usesServiceLogin(p) {
		// Native refresh atomically renames auth.json in its parent directory.
		rw = append(rw, filepath.Join(userHome, ".codex"))
	}
	return rw, ro
}

func privateDirs(dir string) error {
	for _, path := range []string{filepath.Dir(dir), dir, filepath.Join(dir, "live")} {
		fi, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !fi.IsDir() || fi.Mode().Perm()&0077 != 0 {
			return fmt.Errorf("expected a private directory at %s", path)
		}
	}
	return nil
}

// hookState returns only the native trust entry that Codex wrote for this
// exact hook path. Never synthesize trust or copy other settings forward.
func hookState(home string, data []byte) []byte {
	section := fmt.Sprintf("[hooks.state.%q]", filepath.Join(home, "hooks.json")+":pre_tool_use:0:0")
	re := regexp.MustCompile("(?m)^" + regexp.QuoteMeta(section) + `\ntrusted_hash = "sha256:[a-f0-9]{64}"$`)
	match := re.FindIndex(data)
	if match == nil {
		return nil
	}
	// Only carry forward a standalone review entry. In particular,
	// never discard a following enabled=false and reactivate the hook.
	rest := bytes.TrimSpace(data[match[1]:])
	if len(rest) > 0 && rest[0] != '[' {
		return nil
	}
	return data[match[0]:match[1]]
}

// Inspect only file metadata. Native login status checks the credential.
func checkLoginFile(home string) error {
	info, err := os.Lstat(filepath.Join(home, "auth.json"))
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return fmt.Errorf("codex requires a private regular auth.json file under %s", home)
	}
	return nil
}

// Managed sessions require the exact live policy. Outside confinement
// only the operator can review the hook in the native client.
func (a Adapter) Ready(p core.Profile, l backend.Launch) bool {
	if !managedGateReady(p, l) {
		return false
	}
	if !a.reviewed(p) || !memoryMatches(p, l) {
		return false
	}
	want, err := gateDefinition(p, l)
	if err != nil {
		return false
	}
	got, err := readSetting(filepath.Join(p.Transcript.Path, "live", "hooks.json"))
	if err != nil || !bytes.Equal(got, want) {
		return false
	}
	// Do not adopt a pane or paste into it when the transcript follower
	// cannot identify a primary conversation.
	_, err = scanRollout(p.Transcript.Path)
	return err == nil
}

// readSetting refuses substituted links both when checking a running
// session and when considering its review for the next launch.
func readSetting(path string) ([]byte, error) {
	file, err := openSetting(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	return io.ReadAll(file)
}

func openSetting(path string) (*os.File, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || workfile.Links(info) != 1 {
		return nil, errors.New("expected a regular Codex settings file")
	}
	file, err := os.OpenFile(path, os.O_RDONLY|workfile.NoFollow, 0)
	if err != nil {
		return nil, err
	}
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) || workfile.Links(opened) != 1 {
		_ = file.Close()
		return nil, errors.New("codex settings file changed while opening")
	}
	return file, nil
}

// Reviewed checks profile state for the external live-test client. The
// daemon also checks the exact launch definition in Ready.
func (a Adapter) Reviewed(p core.Profile) bool {
	return a.reviewed(p)
}

func (a Adapter) reviewed(p core.Profile) bool {
	if a.checkSession(p) != nil {
		return false
	}
	home := filepath.Join(p.Transcript.Path, "live")
	config, err := readSetting(filepath.Join(home, "config.toml"))
	if err != nil || !toolSettingsMatch(config, p) {
		return false
	}
	// A daemon restart must not adopt a session under changed write access
	// or a different billing mode.
	writeShell := bytes.Contains(config, []byte(`default_permissions = "pao"`))
	shell := writeShell || bytes.Contains(config, []byte(`default_permissions = "pao-read"`))
	if shellEnabled(p) != shell || edits(p) != (writeShell || bytes.Contains(config, []byte(`sandbox_mode = "workspace-write"`))) {
		return false
	}
	native := bytes.Contains(config, []byte(`forced_login_method = "chatgpt"`))
	if native != subscription(p) || (native && checkProfileLogin(p, false) != nil) {
		return false
	}
	return checkOwner(p) == nil
}

// refreshHome keeps the hook at a stable path between launches.
func refreshHome(dir string, config, hooks []byte) (string, error) {
	home := filepath.Join(dir, "live")
	old, err := readSetting(filepath.Join(home, "hooks.json"))
	if err == nil && bytes.Equal(old, hooks) {
		prior, _ := readSetting(filepath.Join(home, "config.toml"))
		if state := hookState(home, prior); len(state) > 0 {
			config = append(config, '\n')
			config = append(config, state...)
			config = append(config, '\n')
		}
	}
	for _, f := range []struct {
		name string
		data []byte
	}{{"config.toml", config}, {"hooks.json", hooks}} {
		if err := replace(home, f.name, f.data); err != nil {
			return "", err
		}
	}
	return home, nil
}

// Replace by rename so a stale link cannot redirect either write.
func replace(home, name string, data []byte) error {
	tmp, err := os.CreateTemp(home, "."+name+"-")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, err = tmp.Write(data)
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(home, name))
}

// ReleaseProvisioned removes only a stopped profile's private state. Its login
// is a symlink. Removing the link leaves the service login in place.
func (a Adapter) ReleaseProvisioned(p core.Profile) error {
	if !p.ProvisionedLogin || !usesServiceLogin(p) {
		return errors.New("expected an owned profile")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dir := a.TranscriptDir(home, p)
	if dir != p.Transcript.Path {
		return errors.New("unexpected profile transcript path")
	}
	if err := privateDirs(dir); err != nil {
		return err
	}
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err := checkOwner(p); err != nil {
		return err
	}
	// Keep the ownership proof until every private file has been removed.
	// A partial failure must still be verifiable on the next attempt.
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() != "owner" {
			if err := os.RemoveAll(filepath.Join(dir, entry.Name())); err != nil {
				return err
			}
		}
	}
	if err := os.Remove(filepath.Join(dir, "owner")); err != nil {
		return err
	}
	return os.Remove(dir)
}
