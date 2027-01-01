package configsync

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yaad-index/personal-agent-orchestrator/internal/testdir"
)

func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@e", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@e")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	return strings.TrimSpace(string(out))
}

func commit(t *testing.T, dir, body string) string {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "pao.yaml"), []byte(body), 0o600))
	run(t, dir, "add", "-A")
	run(t, dir, "commit", "-q", "-m", body)
	return run(t, dir, "rev-parse", "HEAD")
}

// setup makes an origin with one good commit and a clone of it.
func setup(t *testing.T) (origin, clone string, f Folder) {
	t.Helper()
	base := t.TempDir()
	origin = filepath.Join(base, "origin")
	require.NoError(t, os.Mkdir(origin, 0o700))
	run(t, origin, "init", "-q", "-b", "main")
	commit(t, origin, "good1")
	clone = filepath.Join(base, "clone")
	run(t, base, "clone", "-q", origin, clone)
	f = Folder{Config: filepath.Join(clone, "pao.yaml"), Check: func(p string) error {
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if strings.HasPrefix(string(b), "bad") {
			return errors.New("invalid")
		}
		return nil
	}}
	return origin, clone, f
}

func TestSyncMovesToValidTip(t *testing.T) {
	origin, clone, f := setup(t)
	tip := commit(t, origin, "good2")
	res, err := f.Sync(context.Background(), "", "")
	require.NoError(t, err)
	assert.True(t, res.Changed)
	assert.Equal(t, tip, res.Current)
	assert.Equal(t, tip, run(t, clone, "rev-parse", "HEAD"))
	res, err = f.Sync(context.Background(), "", "")
	require.NoError(t, err)
	assert.False(t, res.Changed)
}

func TestSyncRefusesInvalidAndKeepsFolder(t *testing.T) {
	origin, clone, f := setup(t)
	before := run(t, clone, "rev-parse", "HEAD")
	commit(t, origin, "bad2")
	_, err := f.Sync(context.Background(), "", "")
	require.ErrorContains(t, err, "does not validate")
	assert.Equal(t, before, run(t, clone, "rev-parse", "HEAD"))
	b, _ := os.ReadFile(filepath.Join(clone, "pao.yaml"))
	assert.Equal(t, "good1", string(b))
}

func TestSyncRefusesDirtyFolder(t *testing.T) {
	origin, clone, f := setup(t)
	commit(t, origin, "good2")
	require.NoError(t, os.WriteFile(filepath.Join(clone, "pao.yaml"), []byte("hand edit"), 0o600))
	_, err := f.Sync(context.Background(), "", "")
	require.ErrorContains(t, err, "uncommitted")
}

func TestRollbackPinsAndSyncReturns(t *testing.T) {
	origin, clone, f := setup(t)
	first := run(t, clone, "rev-parse", "HEAD")
	tip := commit(t, origin, "good2")
	_, err := f.Sync(context.Background(), "", "")
	require.NoError(t, err)

	res, err := f.Rollback(context.Background(), first)
	require.NoError(t, err)
	assert.Equal(t, tip, res.Previous)
	assert.Equal(t, first, res.Current)
	b, _ := os.ReadFile(filepath.Join(clone, "pao.yaml"))
	assert.Equal(t, "good1", string(b))

	_, err = f.Sync(context.Background(), "", "")
	require.ErrorContains(t, err, "--branch")
	res, err = f.Sync(context.Background(), "", "main")
	require.NoError(t, err)
	assert.Equal(t, tip, res.Current)
}

func TestRollbackRefusesInvalidAndBadRefs(t *testing.T) {
	origin, clone, f := setup(t)
	bad := commit(t, origin, "bad2")
	run(t, clone, "pull", "-q")
	_, err := f.Rollback(context.Background(), bad)
	require.ErrorContains(t, err, "does not validate")
	_, err = f.Rollback(context.Background(), "nope")
	require.ErrorContains(t, err, "unknown ref")
	_, err = f.Rollback(context.Background(), "--output=x")
	require.ErrorContains(t, err, "not a ref")
}

func TestSyncRefusesLocalCommitsAndKeepsPin(t *testing.T) {
	origin, clone, f := setup(t)
	good := run(t, clone, "rev-parse", "HEAD")
	// A local commit the remote lacks, and a remote commit that is good.
	bad := commit(t, clone, "bad-local")
	commit(t, origin, "good2")
	_, err := f.Sync(context.Background(), "", "")
	require.ErrorContains(t, err, "conflict")
	require.ErrorContains(t, err, "pao.yaml")
	assert.Equal(t, bad, run(t, clone, "rev-parse", "HEAD"))

	// Pinned to a good commit with main holding the local commit: the pin and
	// tree stay put on refusal.
	run(t, clone, "checkout", "-q", "--detach", good)
	_, err = f.Sync(context.Background(), "", "main")
	require.ErrorContains(t, err, "nothing was replayed or pushed")
	assert.Equal(t, good, run(t, clone, "rev-parse", "HEAD"))
	assert.Empty(t, run(t, clone, "branch", "--show-current"))
}

func TestMovesRefuseToOverwriteIgnoredFiles(t *testing.T) {
	origin, clone, f := setup(t)
	require.NoError(t, os.WriteFile(filepath.Join(origin, ".gitignore"), []byte("notes\n"), 0o600))
	commit(t, origin, "good2")
	_, err := f.Sync(context.Background(), "", "")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(clone, "notes"), []byte("secret"), 0o600))

	// Roll back to a commit before the ignore rule, then make one that tracks notes.
	require.NoError(t, os.WriteFile(filepath.Join(origin, "notes"), []byte("tracked"), 0o600))
	run(t, origin, "add", "-f", "notes")
	tracked := commit(t, origin, "good3")
	head := run(t, clone, "rev-parse", "HEAD")
	_, err = f.Sync(context.Background(), "", "")
	require.ErrorContains(t, err, "notes")
	assert.Equal(t, head, run(t, clone, "rev-parse", "HEAD"))
	b, _ := os.ReadFile(filepath.Join(clone, "notes"))
	assert.Equal(t, "secret", string(b))

	run(t, clone, "fetch", "-q")
	_, err = f.Rollback(context.Background(), tracked)
	require.ErrorContains(t, err, "notes")
	assert.Equal(t, head, run(t, clone, "rev-parse", "HEAD"))
	b, _ = os.ReadFile(filepath.Join(clone, "notes"))
	assert.Equal(t, "secret", string(b))
}

func TestRollbackRefusesATrackedFileOverLocalDirectory(t *testing.T) {
	origin, clone, f := setup(t)
	require.NoError(t, os.WriteFile(filepath.Join(origin, ".gitignore"), []byte("notes/\n"), 0o600))
	commit(t, origin, "good2")
	require.NoError(t, os.Remove(filepath.Join(origin, ".gitignore")))
	require.NoError(t, os.WriteFile(filepath.Join(origin, "notes"), []byte("tracked"), 0o600))
	tracked := commit(t, origin, "good3")
	run(t, clone, "fetch", "-q")
	run(t, clone, "checkout", "-q", "--detach", "origin/main~1")
	require.NoError(t, os.MkdirAll(filepath.Join(clone, "notes"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(clone, "notes", "local"), []byte("secret"), 0o600))
	head := run(t, clone, "rev-parse", "HEAD")

	_, err := f.Rollback(context.Background(), tracked)
	require.ErrorContains(t, err, "notes")
	assert.Equal(t, head, run(t, clone, "rev-parse", "HEAD"))
	b, _ := os.ReadFile(filepath.Join(clone, "notes", "local"))
	assert.Equal(t, "secret", string(b))
}

func TestSyncDoesNotPassThroughAnOlderLocalTip(t *testing.T) {
	origin, clone, f := setup(t)
	// Local main tracks notes; the remote tip drops and ignores it.
	require.NoError(t, os.WriteFile(filepath.Join(origin, "notes"), []byte("tracked"), 0o600))
	commit(t, origin, "good2")
	run(t, clone, "pull", "-q", "--ff-only")
	run(t, origin, "rm", "-q", "--cached", "notes")
	require.NoError(t, os.WriteFile(filepath.Join(origin, ".gitignore"), []byte("notes\n"), 0o600))
	tip := commit(t, origin, "good3")
	run(t, clone, "fetch", "-q")
	// Pin to the remote tip, then write a local ignored notes file.
	run(t, clone, "checkout", "-q", "--detach", tip)
	require.NoError(t, os.WriteFile(filepath.Join(clone, "notes"), []byte("secret"), 0o600))

	res, err := f.Sync(context.Background(), "", "main")
	require.NoError(t, err)
	assert.Equal(t, tip, res.Current)
	assert.Equal(t, tip, run(t, clone, "rev-parse", "main"))
	b, _ := os.ReadFile(filepath.Join(clone, "notes"))
	assert.Equal(t, "secret", string(b))
}

// A tracked path that begins with a space must still be matched against the
// local files, so the NUL-delimited output is read verbatim.
func TestRollbackKeepsLocalFilesWithLeadingSpace(t *testing.T) {
	origin, clone, f := setup(t)
	require.NoError(t, os.WriteFile(filepath.Join(origin, ".gitignore"), []byte("*notes\n"), 0o600))
	commit(t, origin, "good2")
	require.NoError(t, os.WriteFile(filepath.Join(origin, " notes"), []byte("tracked"), 0o600))
	run(t, origin, "add", "-f", " notes")
	tracked := commit(t, origin, "good3")
	run(t, origin, "rm", "-q", "--cached", " notes")
	commit(t, origin, "good4")
	run(t, clone, "pull", "-q", "--ff-only")
	require.NoError(t, os.WriteFile(filepath.Join(clone, " notes"), []byte("secret"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(clone, " backup-notes"), []byte("secret2"), 0o600))
	head := run(t, clone, "rev-parse", "HEAD")

	_, err := f.Rollback(context.Background(), tracked)
	require.Error(t, err)
	assert.Equal(t, head, run(t, clone, "rev-parse", "HEAD"))
	b, _ := os.ReadFile(filepath.Join(clone, " notes"))
	assert.Equal(t, "secret", string(b))
}

// A tracked file that is an ancestor of a deeper local file is refused.
func TestRollbackRefusesATrackedFileOverDeepLocalFile(t *testing.T) {
	origin, clone, f := setup(t)
	require.NoError(t, os.WriteFile(filepath.Join(origin, ".gitignore"), []byte("notes\n"), 0o600))
	commit(t, origin, "good2")
	run(t, clone, "pull", "-q", "--ff-only")
	require.NoError(t, os.MkdirAll(filepath.Join(clone, "notes", "a", "b"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(clone, "notes", "a", "b", "local"), []byte("secret"), 0o600))
	require.NoError(t, os.Remove(filepath.Join(origin, ".gitignore")))
	require.NoError(t, os.WriteFile(filepath.Join(origin, "notes"), []byte("tracked"), 0o600))
	tracked := commit(t, origin, "good3")
	run(t, clone, "fetch", "-q")
	head := run(t, clone, "rev-parse", "HEAD")

	_, err := f.Rollback(context.Background(), tracked)
	require.ErrorContains(t, err, "notes")
	assert.Equal(t, head, run(t, clone, "rev-parse", "HEAD"))
	b, _ := os.ReadFile(filepath.Join(clone, "notes", "a", "b", "local"))
	assert.Equal(t, "secret", string(b))
}

func TestStateSaysWhereAGitFolderStands(t *testing.T) {
	_, clone, f := setup(t)
	st, err := f.State(context.Background())
	require.NoError(t, err)
	assert.Equal(t, run(t, clone, "rev-parse", "HEAD"), st.Commit)
	assert.Equal(t, "main", st.Branch)

	plain := testdir.OutsideGit(t)
	require.NoError(t, os.WriteFile(filepath.Join(plain, "pao.yaml"), []byte("good"), 0o600))
	_, err = Folder{Config: filepath.Join(plain, "pao.yaml")}.State(context.Background())
	assert.Error(t, err, "a folder outside git has no state to sync")
}

func TestSyncValidatesAndInstallsPinnedSkillSubmodules(t *testing.T) {
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	origin, clone, f := setup(t)
	nested := t.TempDir()
	run(t, nested, "init", "-q")
	commit(t, nested, "nested")
	source := t.TempDir()
	run(t, source, "init", "-q")
	run(t, source, "submodule", "add", nested, "tools")
	require.NoError(t, os.WriteFile(filepath.Join(source, "index.yaml"), []byte("skills: []"), 0600))
	pinned := commit(t, source, "first")
	run(t, origin, "submodule", "add", source, "skills")
	commit(t, origin, "with skills")
	latest := commit(t, source, "second")
	run(t, filepath.Join(origin, "skills"), "fetch")
	f.Check = func(path string) error {
		dir := filepath.Join(filepath.Dir(path), "skills")
		if _, err := os.Stat(filepath.Join(dir, "tools", "pao.yaml")); err != nil {
			return err
		}
		_, err := os.Stat(filepath.Join(dir, "index.yaml"))
		return err
	}
	for _, want := range []string{pinned, latest} {
		run(t, filepath.Join(origin, "skills"), "checkout", want)
		if want == latest {
			commit(t, origin, "updated skills")
		}
		_, err := f.Sync(t.Context(), "", "")
		require.NoError(t, err)
		assert.Equal(t, want, run(t, filepath.Join(clone, "skills"), "rev-parse", "HEAD"))
		require.NoError(t, f.Check(f.Config))
	}
}
