package daemon

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@e", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@e")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	return strings.TrimSpace(string(out))
}

// commitConfig writes pao.yaml in dir with body after the reload base, and
// commits it.
func commitConfig(t *testing.T, dir, body string) string {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "pao.yaml"), []byte(reloadBase+body), 0o600))
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", "config")
	return gitIn(t, dir, "rev-parse", "HEAD")
}

// syncNode is a node whose configuration folder is a clone of origin, and
// the UI's sync of it with a reloader holding what it loads.
func syncNode(t *testing.T) (origin, clone string, s configSyncer, r *Reloader) {
	t.Helper()
	path, _ := reloadNode(t, "tags:\n  team: {}\n")
	origin = filepath.Dir(path)
	gitIn(t, origin, "init", "-q", "-b", "main")
	commitConfig(t, origin, "tags:\n  team: {}\n")
	clone = filepath.Join(t.TempDir(), "clone")
	gitIn(t, origin, "clone", "-q", origin, clone)
	cpath := filepath.Join(clone, "pao.yaml")
	cfg, _, err := CheckConfig(cpath)
	require.NoError(t, err)
	r = &Reloader{nb: compiledBackends(), Path: cpath, Live: config.NewLive(cfg)}
	return origin, clone, configSyncer{folder: ConfigFolder(cpath), reload: r.Reload}, r
}

func TestTheUISyncMovesTheFolderAndReloads(t *testing.T) {
	origin, clone, s, r := syncNode(t)
	before := gitIn(t, clone, "rev-parse", "HEAD")
	st := s.State(context.Background())
	assert.Equal(t, before, st.Commit)
	assert.Equal(t, "main", st.Branch)
	assert.True(t, st.Git)

	tip := commitConfig(t, origin, "tags:\n  team: {}\n  ops: {}\n")
	got, err := s.Sync(context.Background())
	require.NoError(t, err)
	assert.True(t, got.Changed)
	assert.Equal(t, before, got.Previous)
	assert.Equal(t, tip, got.Current)
	assert.Equal(t, "main", got.Branch)
	assert.Equal(t, []string{"tags"}, got.Applied)
	assert.Empty(t, got.RestartOnly)
	assert.Empty(t, got.ReloadError)
	assert.Equal(t, tip, gitIn(t, clone, "rev-parse", "HEAD"))
	assert.Contains(t, r.Live.Orchestrator().Tags, "ops", "the node took the synced configuration")
}

func TestTheUISyncSaysAlreadyUpToDate(t *testing.T) {
	_, clone, s, r := syncNode(t)
	before := r.Live.Current()
	got, err := s.Sync(context.Background())
	require.NoError(t, err)
	assert.False(t, got.Changed)
	assert.Equal(t, got.Previous, got.Current)
	assert.Equal(t, gitIn(t, clone, "rev-parse", "HEAD"), got.Current)
	assert.Same(t, before, r.Live.Current(), "nothing moved, so nothing reloads")
}

func TestTheUISyncRefusesATipThatDoesNotValidate(t *testing.T) {
	origin, clone, s, r := syncNode(t)
	before := gitIn(t, clone, "rev-parse", "HEAD")
	live := r.Live.Current()
	require.NoError(t, os.WriteFile(filepath.Join(origin, "profiles", "cc.yaml"), []byte("backend: claude-code\nbogus: 1\nstartup:\n  command: run\n  ready_pattern: ready\n  ready_timeout: 30s\ntranscript:\n  format: claude-code\n"), 0o600))
	commitConfig(t, origin, "tags:\n  team: {}\n")
	_, err := s.Sync(context.Background())
	require.ErrorContains(t, err, "does not validate")
	assert.ErrorContains(t, err, "field bogus not found", "the validation error is in the refusal")
	assert.Equal(t, before, gitIn(t, clone, "rev-parse", "HEAD"), "the folder is not moved")
	assert.Same(t, live, r.Live.Current())
}

func TestTheUISyncRefusesUncommittedChanges(t *testing.T) {
	origin, clone, s, _ := syncNode(t)
	commitConfig(t, origin, "tags:\n  team: {}\n  ops: {}\n")
	require.NoError(t, os.WriteFile(filepath.Join(clone, "pao.yaml"), []byte(reloadBase+"level: 2\n"), 0o600))
	_, err := s.Sync(context.Background())
	require.ErrorContains(t, err, "uncommitted changes")
}

func TestTheUISyncNamesARestartOnlyChange(t *testing.T) {
	origin, clone, s, r := syncNode(t)
	live := r.Live.Current()
	tip := commitConfig(t, origin, "tags:\n  team: {}\n  ops: {}\nmessage_window: 9\n")
	got, err := s.Sync(context.Background())
	require.NoError(t, err, "the folder moves; only the reload waits for a restart")
	assert.True(t, got.Changed)
	assert.Equal(t, tip, gitIn(t, clone, "rev-parse", "HEAD"))
	assert.Equal(t, []string{"message_window"}, got.RestartOnly)
	assert.Empty(t, got.Applied)
	assert.Empty(t, got.ReloadError)
	assert.Same(t, live, r.Live.Current(), "the node keeps its last configuration until it restarts")
}

func TestAFolderOutsideGitHasNoUISync(t *testing.T) {
	path, r := reloadNode(t, "")
	s := configSyncer{folder: ConfigFolder(path), reload: r.Reload}
	assert.False(t, s.State(context.Background()).Git)
}

// gitSourcedChannelNode is channelNode's configuration, with a managed file,
// in a git working tree whose origin is a bare repository.
func gitSourcedChannelNode(t *testing.T) (path, mf, origin string) {
	t.Helper()
	path, mf = channelNode(t, true)
	dir := filepath.Dir(path)
	origin = filepath.Join(t.TempDir(), "origin.git")
	gitIn(t, dir, "init", "-q", "--bare", "-b", "main", origin)
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("state/\n"), 0o600))
	gitIn(t, dir, "init", "-q", "-b", "main")
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", "config")
	gitIn(t, dir, "remote", "add", "origin", origin)
	gitIn(t, dir, "push", "-q", "-u", "origin", "main")
	return path, mf, origin
}

func TestARouteChangePaoMakesOnItsOwnIsCommittedAndSyncStillWorks(t *testing.T) {
	path, mf, origin := gitSourcedChannelNode(t)
	dir := filepath.Dir(path)
	cfg, err := config.Load(path)
	require.NoError(t, err)
	var warned atomic.Pointer[func(kind, text string)]
	d, err := routingFiles(cfg, path, config.Loader{Own: ownWrites(&warned)}).defaults()
	require.NoError(t, err)

	_, err = d.Set("mine", "worker")
	require.NoError(t, err)
	assert.Empty(t, gitIn(t, dir, "status", "--porcelain", "--untracked-files=no"), "pao's own write leaves the folder clean")
	assert.Equal(t, gitIn(t, dir, "rev-parse", "HEAD"), gitIn(t, origin, "rev-parse", "main"), "and is pushed")
	msg := gitIn(t, dir, "log", "-1", "--format=%B")
	assert.Contains(t, msg, "pao: routes.assignments v1: default for mine set to worker")
	assert.Equal(t, "managed.yaml", gitIn(t, dir, "show", "--name-only", "--format=", "HEAD"))

	// An agent taken away drops the channel's default: committed too.
	_, err = d.Clear("mine")
	require.NoError(t, err)
	assert.Contains(t, gitIn(t, dir, "log", "-1", "--format=%s"), "default for mine dropped (was worker)")
	_, err = os.Stat(mf)
	require.NoError(t, err)

	res, err := ConfigFolder(path).Sync(context.Background(), "", "")
	require.NoError(t, err, "sync is not blocked by pao's own writes")
	assert.False(t, res.Changed)
}

func TestAnUncommittedOwnWritePromisesARetryOnlyWhenRecorded(t *testing.T) {
	path, mf, _ := gitSourcedChannelNode(t)
	dir := filepath.Dir(path)
	var notices []string
	warn := func(kind, text string) { notices = append(notices, text) }
	var warned atomic.Pointer[func(kind, text string)]
	warned.Store(&warn)
	own := ownWrites(&warned)
	write := func(body string) error {
		return own(mf, []byte(body), "pao: test write", func() error { return os.WriteFile(mf, []byte(body), 0o600) })
	}

	// Recorded, then the commit fails: the next sync commits it.
	hook := filepath.Join(dir, ".git", "hooks", "pre-commit")
	require.NoError(t, os.MkdirAll(filepath.Dir(hook), 0o700))
	require.NoError(t, os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0o700))
	require.NoError(t, write("routes: {}\n"))
	require.Len(t, notices, 1)
	assert.Contains(t, notices[0], "The next 'pao config sync' commits it")

	// Not recorded: no sync commits it, so the operator is told what to do.
	require.NoError(t, os.Remove(filepath.Join(dir, ".git", "pao-owned.json")))
	require.NoError(t, os.Mkdir(filepath.Join(dir, ".git", "pao-owned.json"), 0o700))
	require.NoError(t, write("routes: {a: b}\n"))
	require.Len(t, notices, 2)
	assert.NotContains(t, notices[1], "The next 'pao config sync' commits it")
	assert.Contains(t, notices[1], "committed or reverted by hand")
}

func TestAnUncommittedOwnWriteNoSyncCommitsSaysHowToRecover(t *testing.T) {
	path, mf, _ := gitSourcedChannelNode(t)
	dir := filepath.Dir(path)
	var notices []string
	warn := func(kind, text string) { notices = append(notices, text) }
	var warned atomic.Pointer[func(kind, text string)]
	warned.Store(&warn)
	own := ownWrites(&warned)
	write := func(body string) error {
		return own(mf, []byte(body), "pao: test write", func() error { return os.WriteFile(mf, []byte(body), 0o600) })
	}

	// A version staged by hand: sync refuses until it is unstaged.
	require.NoError(t, os.WriteFile(mf, []byte("routes: {x: y}\n"), 0o600))
	gitIn(t, dir, "add", filepath.Base(mf))
	require.NoError(t, write("routes: {}\n"))
	require.Len(t, notices, 1)
	assert.NotContains(t, notices[0], "The next 'pao config sync' commits it")
	assert.Contains(t, notices[0], "git restore --staged")
	gitIn(t, dir, "restore", "--staged", filepath.Base(mf))
	require.NoError(t, os.Remove(mf))
	require.NoError(t, os.Remove(filepath.Join(dir, ".git", "pao-owned.json")))

	// A pinned folder: sync commits nothing there.
	gitIn(t, dir, "checkout", "-q", "--detach")
	require.NoError(t, write("routes: {a: b}\n"))
	require.Len(t, notices, 2)
	assert.NotContains(t, notices[1], "The next 'pao config sync' commits it")
	assert.Contains(t, notices[1], "while the folder is pinned")
	assert.Contains(t, notices[1], "committed or reverted by hand")
}
