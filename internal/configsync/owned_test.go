package configsync

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// own writes body to the clone's managed.yaml as pao's own write.
func own(t *testing.T, clone, body string) ([]Committed, error) {
	t.Helper()
	path := filepath.Join(clone, "managed.yaml")
	done, commitErr, err := Writes{}.Own(context.Background(), path, []byte(body), "pao: routes.assignments v2: default for team dropped", func() error {
		return os.WriteFile(path, []byte(body), 0o600)
	})
	require.NoError(t, err)
	return done, commitErr
}

// failCommits makes every commit in the clone fail, as a refusing hook does.
func failCommits(t *testing.T, clone string) func() {
	t.Helper()
	hook := filepath.Join(clone, ".git", "hooks", "pre-commit")
	require.NoError(t, os.MkdirAll(filepath.Dir(hook), 0o700))
	require.NoError(t, os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0o700))
	return func() { require.NoError(t, os.Remove(hook)) }
}

func TestPaosOwnWriteIsCommittedAndPushed(t *testing.T) {
	origin, clone, f := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	done, commitErr := own(t, clone, "routes: {}\n")
	require.NoError(t, commitErr)
	require.Len(t, done, 1)
	assert.True(t, done[0].Pushed)
	assert.Equal(t, done[0].Commit, run(t, origin, "rev-parse", "main"))
	assert.Equal(t, "pao: routes.assignments v2: default for team dropped", run(t, clone, "log", "-1", "--format=%s"))
	assert.Empty(t, run(t, clone, "status", "--porcelain", "--untracked-files=no"))

	res, err := f.Sync(context.Background(), "", "")
	require.NoError(t, err)
	assert.False(t, res.Changed)
}

func TestSyncCommitsPaosOwnWriteLeftUncommitted(t *testing.T) {
	origin, clone, f := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	require.NoError(t, os.WriteFile(filepath.Join(clone, "managed.yaml"), []byte("{}\n"), 0o600))
	run(t, clone, "add", "managed.yaml")
	run(t, clone, "commit", "-q", "-m", "managed")
	run(t, clone, "push", "-q", "origin", "main")

	restore := failCommits(t, clone)
	_, commitErr := own(t, clone, "routes: {}\n")
	require.Error(t, commitErr, "the commit fails; the write stays")
	restore()
	assert.Contains(t, run(t, clone, "status", "--porcelain", "--untracked-files=no"), "managed.yaml")

	res, err := f.Sync(context.Background(), "", "")
	require.NoError(t, err, "sync is never blocked by pao's own write")
	assert.NotEmpty(t, res.Owned)
	assert.True(t, res.Pushed)
	assert.Equal(t, res.Owned, run(t, origin, "rev-parse", "main"))
	assert.Equal(t, "pao: routes.assignments v2: default for team dropped", run(t, clone, "log", "-1", "--format=%s"))
	assert.Empty(t, run(t, clone, "status", "--porcelain", "--untracked-files=no"))
}

// ownFailing is pao's own write of body to the clone's managed.yaml that
// fails: before it touches the file, or, with landed, after it replaced it.
func ownFailing(t *testing.T, clone, body string, landed bool) {
	t.Helper()
	path := filepath.Join(clone, "managed.yaml")
	_, _, err := Writes{}.Own(context.Background(), path, []byte(body), "pao: second write", func() error {
		if landed {
			require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
		}
		return os.ErrPermission
	})
	require.ErrorIs(t, err, os.ErrPermission)
}

func TestAFailedSecondWriteKeepsTheFirstWritesRecord(t *testing.T) {
	origin, clone, f := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	require.NoError(t, os.WriteFile(filepath.Join(clone, "managed.yaml"), []byte("{}\n"), 0o600))
	run(t, clone, "add", "managed.yaml")
	run(t, clone, "commit", "-q", "-m", "managed")
	run(t, clone, "push", "-q", "origin", "main")

	restore := failCommits(t, clone)
	_, commitErr := own(t, clone, "routes: {}\n")
	require.Error(t, commitErr)
	restore()
	// A second write fails before it replaces the file: the first write's
	// content is still on disk, and still pao's to commit.
	ownFailing(t, clone, "routes: {a: b}\n", false)

	res, err := f.Sync(context.Background(), "", "")
	require.NoError(t, err, "the first write is still pao's own")
	assert.NotEmpty(t, res.Owned)
	assert.True(t, res.Pushed)
	assert.Equal(t, res.Owned, run(t, origin, "rev-parse", "main"))
	assert.Equal(t, "pao: routes.assignments v2: default for team dropped", run(t, clone, "log", "-1", "--format=%s"))
	assert.Equal(t, "routes: {}\n", run(t, clone, "show", "HEAD:managed.yaml")+"\n")
	assert.Empty(t, run(t, clone, "status", "--porcelain", "--untracked-files=no"))
}

func TestAWriteThatFailsAfterReplacingTheFileIsStillCommittedBySync(t *testing.T) {
	origin, clone, f := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	require.NoError(t, os.WriteFile(filepath.Join(clone, "managed.yaml"), []byte("{}\n"), 0o600))
	run(t, clone, "add", "managed.yaml")
	run(t, clone, "commit", "-q", "-m", "managed")
	run(t, clone, "push", "-q", "origin", "main")

	restore := failCommits(t, clone)
	_, commitErr := own(t, clone, "routes: {}\n")
	require.Error(t, commitErr)
	restore()
	// The second write replaces the file and then reports an error (as a
	// failed sync of the directory after the rename does).
	ownFailing(t, clone, "routes: {a: b}\n", true)

	res, err := f.Sync(context.Background(), "", "")
	require.NoError(t, err, "what is on disk is pao's second write")
	assert.NotEmpty(t, res.Owned)
	assert.True(t, res.Pushed)
	assert.Equal(t, res.Owned, run(t, origin, "rev-parse", "main"))
	assert.Equal(t, "pao: second write", run(t, clone, "log", "-1", "--format=%s"))
	assert.Equal(t, "routes: {a: b}\n", run(t, clone, "show", "HEAD:managed.yaml")+"\n")
	assert.Empty(t, run(t, clone, "status", "--porcelain", "--untracked-files=no"))
}

func TestSyncRefusesAHandEditStagedUnderAFilePaoWrote(t *testing.T) {
	_, clone, f := setup(t)
	require.NoError(t, os.WriteFile(filepath.Join(clone, "managed.yaml"), []byte("{}\n"), 0o600))
	run(t, clone, "add", "managed.yaml")
	run(t, clone, "commit", "-q", "-m", "managed")
	before := run(t, clone, "rev-parse", "HEAD")

	restore := failCommits(t, clone)
	_, commitErr := own(t, clone, "routes: {}\n")
	require.Error(t, commitErr)
	restore()
	// A different version is staged by hand, then only the working file is
	// put back as pao wrote it: committing would replace the staged one.
	path := filepath.Join(clone, "managed.yaml")
	require.NoError(t, os.WriteFile(path, []byte("routes: {}\n# mine\n"), 0o600))
	run(t, clone, "add", "managed.yaml")
	blob := run(t, clone, "rev-parse", ":managed.yaml")
	require.NoError(t, os.WriteFile(path, []byte("routes: {}\n"), 0o600))

	_, err := f.Sync(context.Background(), "", "")
	require.ErrorContains(t, err, "uncommitted changes")
	require.ErrorContains(t, err, "managed.yaml")
	assert.Equal(t, before, run(t, clone, "rev-parse", "HEAD"), "nothing was committed for pao")
	assert.Equal(t, blob, run(t, clone, "rev-parse", ":managed.yaml"), "the staged version is kept")
}

func TestPaosNextWriteKeepsAHandEditStagedUnderTheFile(t *testing.T) {
	_, clone, f := setup(t)
	require.NoError(t, os.WriteFile(filepath.Join(clone, "managed.yaml"), []byte("{}\n"), 0o600))
	run(t, clone, "add", "managed.yaml")
	run(t, clone, "commit", "-q", "-m", "managed")
	before := run(t, clone, "rev-parse", "HEAD")

	restore := failCommits(t, clone)
	_, commitErr := own(t, clone, "routes: {}\n")
	require.Error(t, commitErr)
	restore()
	path := filepath.Join(clone, "managed.yaml")
	require.NoError(t, os.WriteFile(path, []byte("routes: {}\n# mine\n"), 0o600))
	run(t, clone, "add", "managed.yaml")
	blob := run(t, clone, "rev-parse", ":managed.yaml")

	// pao writes the file again: committing it would replace the version
	// staged by hand, so the write lands and its commit is refused.
	done, commitErr := own(t, clone, "routes: {a: b}\n")
	require.ErrorContains(t, commitErr, "staged")
	assert.Empty(t, done)
	assert.Equal(t, before, run(t, clone, "rev-parse", "HEAD"), "nothing was committed for pao")
	assert.Equal(t, blob, run(t, clone, "rev-parse", ":managed.yaml"), "the staged version is kept")
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "routes: {a: b}\n", string(b), "the write is never blocked")

	_, err = f.Sync(context.Background(), "", "")
	require.ErrorContains(t, err, "uncommitted changes")
	assert.Equal(t, before, run(t, clone, "rev-parse", "HEAD"))
	assert.Equal(t, blob, run(t, clone, "rev-parse", ":managed.yaml"))
}

func TestPaosNextWriteKeepsAModeChangeStagedByHand(t *testing.T) {
	_, clone, f := setup(t)
	require.NoError(t, os.WriteFile(filepath.Join(clone, "managed.yaml"), []byte("{}\n"), 0o600))
	run(t, clone, "add", "managed.yaml")
	run(t, clone, "commit", "-q", "-m", "managed")
	before := run(t, clone, "rev-parse", "HEAD")

	restore := failCommits(t, clone)
	_, commitErr := own(t, clone, "routes: {}\n")
	require.Error(t, commitErr)
	restore()
	// The executable bit staged by hand over pao's own bytes.
	run(t, clone, "update-index", "--chmod=+x", "managed.yaml")
	staged := run(t, clone, "ls-files", "--stage", "managed.yaml")
	require.True(t, strings.HasPrefix(staged, "100755 "))

	done, commitErr := own(t, clone, "routes: {a: b}\n")
	require.ErrorContains(t, commitErr, "staged")
	assert.Empty(t, done)
	assert.Equal(t, before, run(t, clone, "rev-parse", "HEAD"), "nothing was committed for pao")
	assert.Equal(t, staged, run(t, clone, "ls-files", "--stage", "managed.yaml"), "the staged mode is kept")

	_, err := f.Sync(context.Background(), "", "")
	require.ErrorContains(t, err, "uncommitted changes")
	assert.Equal(t, before, run(t, clone, "rev-parse", "HEAD"))
	assert.Equal(t, staged, run(t, clone, "ls-files", "--stage", "managed.yaml"))
}

func TestSyncRefusesAnExecutableBitSetByHandOnAFilePaoWrote(t *testing.T) {
	origin, clone, f := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	require.NoError(t, os.WriteFile(filepath.Join(clone, "managed.yaml"), []byte("{}\n"), 0o600))
	run(t, clone, "add", "managed.yaml")
	run(t, clone, "commit", "-q", "-m", "managed")
	run(t, clone, "push", "-q", "origin", "main")
	before := run(t, clone, "rev-parse", "HEAD")

	restore := failCommits(t, clone)
	_, commitErr := own(t, clone, "routes: {}\n")
	require.Error(t, commitErr)
	restore()
	// pao's bytes, made executable by hand: git would commit 100755.
	require.NoError(t, os.Chmod(filepath.Join(clone, "managed.yaml"), 0o755))

	_, err := f.Sync(context.Background(), "", "")
	require.ErrorContains(t, err, "uncommitted changes")
	require.ErrorContains(t, err, "managed.yaml")
	assert.Equal(t, before, run(t, clone, "rev-parse", "HEAD"), "nothing was committed for pao")
	assert.Equal(t, before, run(t, origin, "rev-parse", "main"), "nothing was pushed")
}

func TestPaosNextWriteCommitsItsOwnEarlierWriteLeftStaged(t *testing.T) {
	origin, clone, _ := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	require.NoError(t, os.WriteFile(filepath.Join(clone, "managed.yaml"), []byte("{}\n"), 0o600))
	run(t, clone, "add", "managed.yaml")
	run(t, clone, "commit", "-q", "-m", "managed")
	run(t, clone, "push", "-q", "origin", "main")

	// The hook fails after the write was staged: the index holds pao's.
	restore := failCommits(t, clone)
	_, commitErr := own(t, clone, "routes: {}\n")
	require.Error(t, commitErr)
	restore()
	require.NotEmpty(t, run(t, clone, "diff", "--cached", "--name-only"))

	done, commitErr := own(t, clone, "routes: {a: b}\n")
	require.NoError(t, commitErr)
	require.Len(t, done, 1)
	assert.True(t, done[0].Pushed)
	assert.Equal(t, "routes: {a: b}\n", run(t, clone, "show", "HEAD:managed.yaml")+"\n")
	assert.Empty(t, run(t, clone, "status", "--porcelain", "--untracked-files=no"))
}

func TestSyncCommitsANewFilePaoWroteWhoseCommitFailedBeforeStaging(t *testing.T) {
	origin, clone, f := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	// managed.yaml is not there yet, and the index is locked, so git add
	// fails and the new file is left untracked.
	lock := filepath.Join(clone, ".git", "index.lock")
	require.NoError(t, os.WriteFile(lock, nil, 0o600))
	_, commitErr := own(t, clone, "routes: {}\n")
	require.Error(t, commitErr, "the commit fails; the write stays")
	require.NoError(t, os.Remove(lock))
	assert.Contains(t, run(t, clone, "status", "--porcelain", "--untracked-files=all"), "?? managed.yaml")

	res, err := f.Sync(context.Background(), "", "")
	require.NoError(t, err)
	assert.NotEmpty(t, res.Owned)
	assert.True(t, res.Pushed)
	assert.Equal(t, res.Owned, run(t, origin, "rev-parse", "main"))
	assert.Equal(t, "pao: routes.assignments v2: default for team dropped", run(t, clone, "log", "-1", "--format=%s"))
	assert.Equal(t, "routes: {}\n", run(t, clone, "show", "HEAD:managed.yaml")+"\n")
	assert.Empty(t, run(t, clone, "status", "--porcelain", "--untracked-files=all", "--", "managed.yaml"))
}

func TestSyncCommitsATrackedFilePaoWroteWhoseCommitFailedBeforeStaging(t *testing.T) {
	origin, clone, f := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	require.NoError(t, os.WriteFile(filepath.Join(clone, "managed.yaml"), []byte("{}\n"), 0o600))
	run(t, clone, "add", "managed.yaml")
	run(t, clone, "commit", "-q", "-m", "managed")
	run(t, clone, "push", "-q", "origin", "main")
	// The index is locked, so git add fails and the change to the tracked
	// file is left unstaged: the first status entry is " M managed.yaml".
	lock := filepath.Join(clone, ".git", "index.lock")
	require.NoError(t, os.WriteFile(lock, nil, 0o600))
	_, commitErr := own(t, clone, "routes: {}\n")
	require.Error(t, commitErr, "the commit fails; the write stays")
	require.NoError(t, os.Remove(lock))
	assert.Contains(t, run(t, clone, "status", "--porcelain", "--untracked-files=no"), "M managed.yaml")

	res, err := f.Sync(context.Background(), "", "")
	require.NoError(t, err)
	assert.NotEmpty(t, res.Owned)
	assert.True(t, res.Pushed)
	assert.Equal(t, res.Owned, run(t, origin, "rev-parse", "main"))
	assert.Equal(t, "pao: routes.assignments v2: default for team dropped", run(t, clone, "log", "-1", "--format=%s"))
	assert.Equal(t, "routes: {}\n", run(t, clone, "show", "HEAD:managed.yaml")+"\n")
	assert.Empty(t, run(t, clone, "status", "--porcelain", "--untracked-files=no"))
}

func TestSyncStillRefusesAHandEditToAFilePaoWrites(t *testing.T) {
	_, clone, f := setup(t)
	require.NoError(t, os.WriteFile(filepath.Join(clone, "managed.yaml"), []byte("{}\n"), 0o600))
	run(t, clone, "add", "managed.yaml")
	run(t, clone, "commit", "-q", "-m", "managed")
	before := run(t, clone, "rev-parse", "HEAD")

	restore := failCommits(t, clone)
	_, commitErr := own(t, clone, "routes: {}\n")
	require.Error(t, commitErr)
	restore()
	// Edited by hand after pao wrote it: not pao's to commit.
	require.NoError(t, os.WriteFile(filepath.Join(clone, "managed.yaml"), []byte("routes: {}\n# mine\n"), 0o600))

	_, err := f.Sync(context.Background(), "", "")
	require.ErrorContains(t, err, "uncommitted changes")
	require.ErrorContains(t, err, "managed.yaml")
	assert.Equal(t, before, run(t, clone, "rev-parse", "HEAD"), "nothing was committed for pao")

	// Put back as pao wrote it, but as a symlink to a file of the same
	// bytes: git would commit the link, so it is not pao's to commit.
	path := filepath.Join(clone, "managed.yaml")
	require.NoError(t, os.WriteFile(path+".mine", []byte("routes: {}\n"), 0o600))
	require.NoError(t, os.Remove(path))
	require.NoError(t, os.Symlink("managed.yaml.mine", path))
	_, err = f.Sync(context.Background(), "", "")
	require.ErrorContains(t, err, "uncommitted changes")
	require.ErrorContains(t, err, "managed.yaml")
	assert.Equal(t, before, run(t, clone, "rev-parse", "HEAD"), "the link was not committed for pao")
	require.NoError(t, os.Remove(path))
	require.NoError(t, os.Remove(path+".mine"))
	require.NoError(t, os.WriteFile(path, []byte("routes: {}\n# mine\n"), 0o600))

	// A hand edit pao never wrote at all is refused too.
	require.NoError(t, os.WriteFile(filepath.Join(clone, "pao.yaml"), []byte("good-by-hand"), 0o600))
	_, err = f.Sync(context.Background(), "", "")
	require.ErrorContains(t, err, "pao.yaml")
	assert.Equal(t, before, run(t, clone, "rev-parse", "HEAD"))
}

func TestADivergedFolderIsRebasedOntoTheRemoteAndPushed(t *testing.T) {
	origin, clone, f := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	remote := commit(t, origin, "good2")
	// pao's own commit, of another file, made while the remote moved.
	done, commitErr := own(t, clone, "routes: {}\n")
	require.NoError(t, commitErr)
	require.Len(t, done, 1)
	require.Error(t, done[0].PushErr, "the remote moved ahead, so the push was rejected")

	res, err := f.Sync(context.Background(), "", "")
	require.NoError(t, err)
	assert.True(t, res.Rebased)
	assert.True(t, res.Pushed)
	assert.True(t, res.Changed)
	tip := run(t, clone, "rev-parse", "HEAD")
	assert.Equal(t, tip, res.Current)
	assert.Equal(t, tip, run(t, origin, "rev-parse", "main"), "the remote has the rebased tip")
	assert.Equal(t, remote, run(t, clone, "rev-parse", "HEAD~1"), "the local commit sits on the remote's")
	assert.Equal(t, "pao: routes.assignments v2: default for team dropped", run(t, clone, "log", "-1", "--format=%s"))
	b, _ := os.ReadFile(filepath.Join(clone, "pao.yaml"))
	assert.Equal(t, "good2", string(b), "the folder holds both changes")
	b, _ = os.ReadFile(filepath.Join(clone, "managed.yaml"))
	assert.Equal(t, "routes: {}\n", string(b))
	assert.Equal(t, "main", run(t, clone, "branch", "--show-current"))
	assert.Empty(t, run(t, clone, "status", "--porcelain", "--untracked-files=no"))
	assert.Len(t, strings.Split(run(t, clone, "worktree", "list"), "\n"), 1, "no scratch worktree is left")
}

func TestADivergedFolderKeepsALocalCommitTheRemoteAddedAndReverted(t *testing.T) {
	origin, clone, f := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	// The remote adds the same managed.yaml pao is about to write, reverts it,
	// and moves on, so its tip lacks the file though the patch is in its history.
	require.NoError(t, os.WriteFile(filepath.Join(origin, "managed.yaml"), []byte("routes: {}\n"), 0o600))
	run(t, origin, "add", "managed.yaml")
	run(t, origin, "commit", "-q", "-m", "add")
	run(t, origin, "revert", "--no-edit", "HEAD")
	remote := commit(t, origin, "good2")
	done, commitErr := own(t, clone, "routes: {}\n")
	require.NoError(t, commitErr)
	require.Len(t, done, 1)
	require.Error(t, done[0].PushErr, "the remote moved ahead, so the push was rejected")

	res, err := f.Sync(context.Background(), "", "")
	require.NoError(t, err)
	assert.True(t, res.Rebased)
	assert.True(t, res.Pushed)
	tip := run(t, clone, "rev-parse", "HEAD")
	assert.Equal(t, tip, run(t, origin, "rev-parse", "main"), "the remote has the rebased tip")
	assert.Equal(t, remote, run(t, clone, "rev-parse", "HEAD~1"), "the local commit sits on the remote's")
	assert.Equal(t, "routes: {}", run(t, origin, "show", "main:managed.yaml"), "pao's write reached the remote")
	b, err := os.ReadFile(filepath.Join(clone, "managed.yaml"))
	require.NoError(t, err, "pao's write is still in the folder")
	assert.Equal(t, "routes: {}\n", string(b))
}

func TestARebasedPushTheRemoteDropsAtOnceIsRefusedAndTheFolderKept(t *testing.T) {
	origin, clone, f := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	remote := commit(t, origin, "good2")
	done, commitErr := own(t, clone, "routes: {}\n")
	require.NoError(t, commitErr)
	require.Len(t, done, 1)
	require.Error(t, done[0].PushErr, "the remote moved ahead, so the push was rejected")
	local := run(t, clone, "rev-parse", "HEAD")
	// A concurrent force-push: right after any push, the remote's main goes
	// back to its tip from before it.
	hook := filepath.Join(origin, ".git", "hooks", "post-receive")
	require.NoError(t, os.WriteFile(hook, []byte("#!/bin/sh\ngit update-ref refs/heads/main "+remote+"\n"), 0o755))

	_, err := f.Sync(context.Background(), "", "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no longer holds them")
	assert.Equal(t, local, run(t, clone, "rev-parse", "HEAD"), "the folder stays on its own commit")
	assert.Equal(t, local, run(t, clone, "rev-parse", "main"), "the branch stays on its own commit")
	assert.Equal(t, remote, run(t, origin, "rev-parse", "main"))
	b, err := os.ReadFile(filepath.Join(clone, "managed.yaml"))
	require.NoError(t, err, "pao's write is still in the folder")
	assert.Equal(t, "routes: {}\n", string(b))
}

func TestAConflictingDivergedFolderIsRefusedAndLeftAsItWas(t *testing.T) {
	origin, clone, f := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	remote := commit(t, origin, "good2")
	local := commit(t, clone, "good3")

	_, err := f.Sync(context.Background(), "", "")
	require.ErrorContains(t, err, "conflict")
	require.ErrorContains(t, err, "pao.yaml")
	require.ErrorContains(t, err, "nothing was replayed or pushed")
	assert.Equal(t, local, run(t, clone, "rev-parse", "HEAD"))
	assert.Equal(t, local, run(t, clone, "rev-parse", "main"))
	assert.Equal(t, "main", run(t, clone, "branch", "--show-current"))
	assert.Empty(t, run(t, clone, "status", "--porcelain"))
	assert.Equal(t, remote, run(t, origin, "rev-parse", "main"), "the remote is untouched")
	b, _ := os.ReadFile(filepath.Join(clone, "pao.yaml"))
	assert.Equal(t, "good3", string(b))
}

func TestADivergedFolderWhoseRebaseDoesNotValidateIsRefused(t *testing.T) {
	origin, clone, f := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	remote := commit(t, origin, "bad2")
	_, commitErr := own(t, clone, "routes: {}\n")
	require.NoError(t, commitErr)
	local := run(t, clone, "rev-parse", "HEAD")

	_, err := f.Sync(context.Background(), "", "")
	require.ErrorContains(t, err, "do not validate")
	assert.Equal(t, local, run(t, clone, "rev-parse", "HEAD"))
	assert.Equal(t, remote, run(t, origin, "rev-parse", "main"))
	assert.Empty(t, run(t, clone, "status", "--porcelain", "--untracked-files=no"))
}

func TestARefusedRebaseLeavesBranchesAloneWithUpdateRefsOn(t *testing.T) {
	origin, clone, f := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	remote := commit(t, origin, "bad2")
	_, commitErr := own(t, clone, "routes: {}\n")
	require.NoError(t, commitErr)
	local := run(t, clone, "rev-parse", "HEAD")
	run(t, clone, "config", "rebase.updateRefs", "true")
	run(t, clone, "checkout", "-q", "--detach")

	_, err := f.Sync(context.Background(), "", "main")
	require.ErrorContains(t, err, "do not validate")
	assert.Equal(t, local, run(t, clone, "rev-parse", "HEAD"))
	assert.Equal(t, local, run(t, clone, "rev-parse", "main"))
	assert.Equal(t, remote, run(t, origin, "rev-parse", "main"))
}

func TestADivergedFolderWhoseCommitsIncludeAMergeIsRefused(t *testing.T) {
	origin, clone, f := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	remote := commit(t, origin, "good2")
	// A side branch merged locally, with managed.yaml added in the merge
	// commit itself: a rebase would drop the merge and the file with it.
	run(t, clone, "switch", "-q", "-c", "side")
	require.NoError(t, os.WriteFile(filepath.Join(clone, "side.yaml"), []byte("side\n"), 0o600))
	run(t, clone, "add", "side.yaml")
	run(t, clone, "commit", "-q", "-m", "side")
	run(t, clone, "switch", "-q", "main")
	run(t, clone, "merge", "-q", "--no-ff", "--no-commit", "side")
	require.NoError(t, os.WriteFile(filepath.Join(clone, "managed.yaml"), []byte("routes: {}\n"), 0o600))
	run(t, clone, "add", "managed.yaml")
	run(t, clone, "commit", "-q", "-m", "merge side")
	local := run(t, clone, "rev-parse", "HEAD")

	_, err := f.Sync(context.Background(), "", "")
	require.ErrorContains(t, err, "merge")
	require.ErrorContains(t, err, "nothing was replayed or pushed")
	assert.Equal(t, local, run(t, clone, "rev-parse", "HEAD"))
	assert.Equal(t, local, run(t, clone, "rev-parse", "main"))
	assert.Equal(t, "main", run(t, clone, "branch", "--show-current"))
	assert.Equal(t, remote, run(t, origin, "rev-parse", "main"), "the remote is untouched")
	b, err := os.ReadFile(filepath.Join(clone, "managed.yaml"))
	require.NoError(t, err)
	assert.Equal(t, "routes: {}\n", string(b))
	assert.Len(t, strings.Split(run(t, clone, "worktree", "list"), "\n"), 1, "no scratch worktree is left")
}

// commitDuringCheck makes a commit on the clone's main, of a new file, at
// the nth call of f's check, as a git client that does not take pao's lock
// would. It returns where the commit is recorded once made.
func commitDuringCheck(t *testing.T, clone string, f *Folder, n int) *string {
	t.Helper()
	var made string
	check, calls := f.Check, 0
	f.Check = func(p string) error {
		if calls++; calls == n {
			require.NoError(t, os.WriteFile(filepath.Join(clone, "side.yaml"), []byte("side\n"), 0o600))
			run(t, clone, "add", "side.yaml")
			run(t, clone, "commit", "-q", "-m", "by hand")
			made = run(t, clone, "rev-parse", "HEAD")
		}
		return check(p)
	}
	return &made
}

func TestACommitMadeWhileTheReplayRunsIsKeptAndNothingPushed(t *testing.T) {
	origin, clone, f := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	remote := commit(t, origin, "good2")
	_, commitErr := own(t, clone, "routes: {}\n")
	require.NoError(t, commitErr)
	made := commitDuringCheck(t, clone, &f, 1)

	_, err := f.Sync(context.Background(), "", "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "nothing was pushed")
	require.NotEmpty(t, *made)
	assert.Equal(t, *made, run(t, clone, "rev-parse", "HEAD"), "the commit made by hand stays")
	assert.Equal(t, *made, run(t, clone, "rev-parse", "main"))
	assert.Equal(t, remote, run(t, origin, "rev-parse", "main"), "nothing was pushed")
	assert.FileExists(t, filepath.Join(clone, "side.yaml"))
	assert.FileExists(t, filepath.Join(clone, "managed.yaml"))
}

func TestACommitMadeAfterTheReplayIsPushedIsKept(t *testing.T) {
	origin, clone, f := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	commit(t, origin, "good2")
	_, commitErr := own(t, clone, "routes: {}\n")
	require.NoError(t, commitErr)
	// The second check is of the remote's tip, after the replay was pushed.
	made := commitDuringCheck(t, clone, &f, 2)

	_, err := f.Sync(context.Background(), "", "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "moved")
	assert.Contains(t, err.Error(), "reconcile")
	require.NotEmpty(t, *made)
	assert.Equal(t, *made, run(t, clone, "rev-parse", "HEAD"), "the commit made by hand stays")
	assert.Equal(t, *made, run(t, clone, "rev-parse", "main"))
	assert.Equal(t, "routes: {}", run(t, origin, "show", "main:managed.yaml"), "the replay was pushed")
	assert.FileExists(t, filepath.Join(clone, "side.yaml"))
	assert.Equal(t, "main", run(t, clone, "branch", "--show-current"))
}

func TestLeavingAPinKeepsACommitMadeOnTheBranchMeanwhile(t *testing.T) {
	origin, clone, f := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	good := run(t, clone, "rev-parse", "HEAD")
	commit(t, origin, "good2")
	_, commitErr := own(t, clone, "routes: {}\n")
	require.NoError(t, commitErr)
	local := run(t, clone, "rev-parse", "main")
	run(t, clone, "checkout", "-q", "--detach", good)
	// Once the replay is pushed, main gets a commit the replay lacks.
	var made string
	check, calls := f.Check, 0
	f.Check = func(p string) error {
		if calls++; calls == 2 {
			tree := run(t, clone, "rev-parse", local+"^{tree}")
			made = run(t, clone, "commit-tree", tree, "-p", local, "-m", "by hand")
			run(t, clone, "update-ref", "refs/heads/main", made)
		}
		return check(p)
	}

	_, err := f.Sync(context.Background(), "", "main")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "moved")
	require.NotEmpty(t, made)
	assert.Equal(t, made, run(t, clone, "rev-parse", "main"), "the branch keeps the commit")
	assert.Equal(t, good, run(t, clone, "rev-parse", "HEAD"), "the pin stays")
	assert.Empty(t, run(t, clone, "branch", "--show-current"))
}

func TestARecoveredCommitIsReportedWhenTheSyncThenFails(t *testing.T) {
	origin, clone, f := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	require.NoError(t, os.WriteFile(filepath.Join(origin, "managed.yaml"), []byte("{}\n"), 0o600))
	run(t, origin, "add", "managed.yaml")
	run(t, origin, "commit", "-q", "-m", "managed")
	run(t, clone, "pull", "-q", "--ff-only")
	// A local commit that conflicts with the remote's.
	commit(t, origin, "good2")
	commit(t, clone, "good3")
	restore := failCommits(t, clone)
	_, commitErr := own(t, clone, "routes: {}\n")
	require.Error(t, commitErr)
	restore()

	res, err := f.Sync(context.Background(), "", "")
	require.Error(t, err)
	require.NotEmpty(t, res.Owned, "the commit of pao's write is reported: %v", err)
	assert.Equal(t, res.Owned, run(t, clone, "rev-parse", "HEAD"))
	assert.Equal(t, res.Owned, res.Current)
	assert.True(t, res.Changed)
	assert.Contains(t, err.Error(), "were committed as "+short(res.Owned))
	assert.Contains(t, err.Error(), "conflict")
	assert.Empty(t, run(t, clone, "status", "--porcelain", "--untracked-files=no"))
}

func TestAWriteThatCouldNotBeRecordedIsMarked(t *testing.T) {
	_, clone, _ := setup(t)
	// The record cannot be saved where a directory holds its name.
	require.NoError(t, os.Mkdir(filepath.Join(clone, ".git", ownedName), 0o700))
	_, commitErr := own(t, clone, "routes: {}\n")
	require.ErrorIs(t, commitErr, ErrUnrecorded)
	b, err := os.ReadFile(filepath.Join(clone, "managed.yaml"))
	require.NoError(t, err, "the write stands")
	assert.Equal(t, "routes: {}\n", string(b))
}

func TestANullRecordIsMarkedAndTheWriteStands(t *testing.T) {
	_, clone, _ := setup(t)
	require.NoError(t, os.WriteFile(filepath.Join(clone, ".git", ownedName), []byte("null\n"), 0o600))
	_, commitErr := own(t, clone, "routes: {}\n")
	require.ErrorIs(t, commitErr, ErrUnrecorded)
	b, err := os.ReadFile(filepath.Join(clone, "managed.yaml"))
	require.NoError(t, err, "the write stands")
	assert.Equal(t, "routes: {}\n", string(b))
}

func TestAnUntrackedFileThereAlreadyIsWrittenButNeverCommitted(t *testing.T) {
	origin, clone, f := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	head := run(t, clone, "rev-parse", "HEAD")
	// The operator keeps a local managed.yaml out of the repository.
	require.NoError(t, os.WriteFile(filepath.Join(clone, "managed.yaml"), []byte("{}\n"), 0o600))

	done, commitErr := own(t, clone, "routes: {}\n")
	require.NoError(t, commitErr)
	assert.Empty(t, done)
	b, err := os.ReadFile(filepath.Join(clone, "managed.yaml"))
	require.NoError(t, err)
	assert.Equal(t, "routes: {}\n", string(b), "the write stands")
	assert.Equal(t, head, run(t, clone, "rev-parse", "HEAD"))
	assert.Contains(t, run(t, clone, "status", "--porcelain", "--untracked-files=all"), "?? managed.yaml")
	_, err = os.Stat(filepath.Join(clone, ".git", ownedName))
	assert.ErrorIs(t, err, os.ErrNotExist, "nothing is recorded for a sync to commit")

	_, err = f.Sync(context.Background(), "", "")
	require.NoError(t, err)
	assert.Equal(t, head, run(t, clone, "rev-parse", "HEAD"))
	assert.Empty(t, run(t, origin, "ls-tree", "main", "managed.yaml"), "the local file never reaches the remote")
	assert.Contains(t, run(t, clone, "status", "--porcelain", "--untracked-files=all"), "?? managed.yaml")
}

// checkoutDuringCheck runs git with args in the clone at the nth call of
// f's check, as a git client that does not take pao's lock would.
func checkoutDuringCheck(t *testing.T, clone string, f *Folder, n int, args ...string) {
	t.Helper()
	check, calls := f.Check, 0
	f.Check = func(p string) error {
		if calls++; calls == n {
			run(t, clone, args...)
		}
		return check(p)
	}
}

func TestASwitchMadeWhileTheReplayRunsIsKeptAndNothingPushed(t *testing.T) {
	origin, clone, f := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	remote := commit(t, origin, "good2")
	_, commitErr := own(t, clone, "routes: {}\n")
	require.NoError(t, commitErr)
	local := run(t, clone, "rev-parse", "HEAD")
	// Another branch at the same tip: the commit is unchanged, the branch
	// is not.
	checkoutDuringCheck(t, clone, &f, 1, "switch", "-q", "-c", "side")

	_, err := f.Sync(context.Background(), "", "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "branch side")
	assert.Contains(t, err.Error(), "nothing was pushed")
	assert.Equal(t, remote, run(t, origin, "rev-parse", "main"), "nothing was pushed")
	assert.Equal(t, local, run(t, clone, "rev-parse", "main"))
	assert.Equal(t, "side", run(t, clone, "branch", "--show-current"))
	assert.Empty(t, run(t, clone, "status", "--porcelain"), "nothing is staged on the other branch")
}

func TestADetachMadeAfterTheReplayIsPushedIsKept(t *testing.T) {
	origin, clone, f := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	commit(t, origin, "good2")
	_, commitErr := own(t, clone, "routes: {}\n")
	require.NoError(t, commitErr)
	local := run(t, clone, "rev-parse", "HEAD")
	// The second check is of the remote's tip, after the replay was pushed.
	checkoutDuringCheck(t, clone, &f, 2, "checkout", "-q", "--detach")

	_, err := f.Sync(context.Background(), "", "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "a pin")
	assert.Contains(t, err.Error(), "reconcile")
	assert.Equal(t, "routes: {}", run(t, origin, "show", "main:managed.yaml"), "the replay was pushed")
	assert.Equal(t, local, run(t, clone, "rev-parse", "main"), "the branch was not moved")
	assert.Equal(t, local, run(t, clone, "rev-parse", "HEAD"))
	assert.Empty(t, run(t, clone, "branch", "--show-current"), "the detach stays")
	assert.Empty(t, run(t, clone, "status", "--porcelain"), "the index and files were not moved")
}

func TestASwitchMadeBeforeAnAheadBranchIsPushedIsKept(t *testing.T) {
	origin, clone, f := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	remote := run(t, origin, "rev-parse", "main")
	restore := failCommits(t, clone)
	_, commitErr := own(t, clone, "routes: {}\n")
	require.Error(t, commitErr)
	restore()
	checkoutDuringCheck(t, clone, &f, 1, "switch", "-q", "-c", "side")

	res, err := f.Sync(context.Background(), "", "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "nothing was pushed")
	require.NotEmpty(t, res.Owned)
	assert.Equal(t, remote, run(t, origin, "rev-parse", "main"), "nothing was pushed")
	assert.Equal(t, "side", run(t, clone, "branch", "--show-current"))
	assert.Equal(t, "side", res.Branch, "the result says where the folder is")
}

// failSubmodulesIn is a git binary that fails "submodule" commands run in
// dir, and runs every other command with git.
func failSubmodulesIn(t *testing.T, dir string) string {
	t.Helper()
	real, err := filepath.EvalSymlinks(dir)
	require.NoError(t, err)
	git, err := exec.LookPath("git")
	require.NoError(t, err)
	bin := filepath.Join(t.TempDir(), "git")
	script := "#!/bin/sh\nif [ \"$1\" = -C ] && { [ \"$2\" = '" + dir + "' ] || [ \"$2\" = '" + real + "' ]; } && [ \"$3\" = submodule ]; then echo 'submodule refused' >&2; exit 1; fi\nexec '" + git + "' \"$@\"\n"
	require.NoError(t, os.WriteFile(bin, []byte(script), 0o700))
	return bin
}

func TestARecoveredCommitIsReportedWithTheFolderWhereItIsWhenSubmodulesFail(t *testing.T) {
	origin, clone, f := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	// The remote's next tip has a .gitmodules, so the folder's submodules
	// are updated once it moves.
	require.NoError(t, os.WriteFile(filepath.Join(origin, ".gitmodules"), nil, 0o600))
	commit(t, origin, "good2")
	restore := failCommits(t, clone)
	_, commitErr := own(t, clone, "routes: {}\n")
	require.Error(t, commitErr)
	restore()
	f.Git = failSubmodulesIn(t, clone)

	res, err := f.Sync(context.Background(), "", "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "submodule")
	assert.Contains(t, err.Error(), "configuration moved to")
	assert.NotContains(t, err.Error(), "not changed")
	require.NotEmpty(t, res.Owned)
	head := run(t, clone, "rev-parse", "HEAD")
	assert.Equal(t, head, res.Current, "the result is where the folder is")
	assert.NotEqual(t, res.Owned, head, "the folder moved past the recovered commit")
	assert.Equal(t, head, run(t, origin, "rev-parse", "main"))
	assert.True(t, res.Changed)
}

func TestARecoveredCommitIsReportedWhenItsRecordThenFails(t *testing.T) {
	_, clone, f := setup(t)
	restore := failCommits(t, clone)
	_, commitErr := own(t, clone, "routes: {}\n")
	require.Error(t, commitErr)
	// A second recorded write, then changed by hand, keeps the record
	// non-empty after the commit, so it is rewritten.
	other := filepath.Join(clone, "other.yaml")
	_, commitErr, err := Writes{}.Own(context.Background(), other, []byte("a\n"), "pao: other", func() error {
		return os.WriteFile(other, []byte("a\n"), 0o600)
	})
	require.NoError(t, err)
	require.Error(t, commitErr)
	restore()
	require.NoError(t, os.WriteFile(other, []byte("by hand\n"), 0o600))
	// The record cannot be rewritten where a directory holds its scratch name.
	require.NoError(t, os.Mkdir(filepath.Join(clone, ".git", ownedName+".tmp"), 0o700))
	before := run(t, clone, "rev-parse", "HEAD")

	res, err := f.Sync(context.Background(), "", "")
	require.Error(t, err)
	require.NotEmpty(t, res.Owned, "the commit is reported: %v", err)
	assert.Equal(t, res.Owned, run(t, clone, "rev-parse", "HEAD"))
	assert.NotEqual(t, before, res.Owned)
	assert.Contains(t, err.Error(), "were committed as "+short(res.Owned))
}

// removeByHand takes managed.yaml out of the repository, keeping the file,
// and commits and pushes that, as an operator does.
func removeByHand(t *testing.T, clone string) {
	t.Helper()
	run(t, clone, "rm", "-q", "--cached", "-f", "managed.yaml")
	run(t, clone, "commit", "-q", "-m", "keep managed.yaml local")
	run(t, clone, "push", "-q", "origin", "main")
}

func TestARemovalCommittedByHandIsKeptByTheNextWriteAndSync(t *testing.T) {
	for _, edited := range []bool{false, true} {
		origin, clone, f := setup(t)
		run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
		require.NoError(t, os.WriteFile(filepath.Join(clone, "managed.yaml"), []byte("{}\n"), 0o600))
		run(t, clone, "add", "managed.yaml")
		run(t, clone, "commit", "-q", "-m", "managed")
		run(t, clone, "push", "-q", "origin", "main")
		restore := failCommits(t, clone)
		_, commitErr := own(t, clone, "routes: {}\n")
		require.Error(t, commitErr, "the commit fails; the write is recorded")
		restore()
		// The bytes still match pao's write, and the record is there.
		removeByHand(t, clone)
		head := run(t, clone, "rev-parse", "HEAD")

		if edited {
			require.NoError(t, os.WriteFile(filepath.Join(clone, "managed.yaml"), []byte("channels: []\n"), 0o600))
			done, commitErr := own(t, clone, "routes: {streams: {}}\n")
			require.NoError(t, commitErr, edited)
			assert.Empty(t, done, edited)
		}
		_, err := f.Sync(context.Background(), "", "")
		require.NoError(t, err, edited)
		assert.Equal(t, head, run(t, clone, "rev-parse", "HEAD"), "nothing committed (edited %v)", edited)
		assert.Empty(t, run(t, origin, "ls-tree", "main", "managed.yaml"), "the removal stands (edited %v)", edited)
		assert.Contains(t, run(t, clone, "status", "--porcelain", "--untracked-files=all"), "?? managed.yaml", edited)
		_, err = os.Stat(filepath.Join(clone, ".git", ownedName))
		assert.ErrorIs(t, err, os.ErrNotExist, "the record is dropped (edited %v)", edited)
	}
}

func TestANewFilePaoCreatedThenCommittedAndRemovedByHandIsNotPutBack(t *testing.T) {
	origin, clone, f := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	lock := filepath.Join(clone, ".git", "index.lock")
	require.NoError(t, os.WriteFile(lock, nil, 0o600))
	_, commitErr := own(t, clone, "routes: {}\n")
	require.Error(t, commitErr, "the commit fails before staging; pao created the file")
	require.NoError(t, os.Remove(lock))
	run(t, clone, "add", "managed.yaml")
	run(t, clone, "commit", "-q", "-m", "managed, by hand")
	removeByHand(t, clone)
	head := run(t, clone, "rev-parse", "HEAD")

	_, err := f.Sync(context.Background(), "", "")
	require.NoError(t, err)
	assert.Equal(t, head, run(t, clone, "rev-parse", "HEAD"))
	assert.Empty(t, run(t, origin, "ls-tree", "main", "managed.yaml"), "the removal stands")
}

func TestANewFileStagedByHandThenUnstagedStaysTheOperators(t *testing.T) {
	origin, clone, f := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	// The operator creates managed.yaml and stages it, never committing it.
	require.NoError(t, os.WriteFile(filepath.Join(clone, "managed.yaml"), []byte("{}\n"), 0o600))
	run(t, clone, "add", "managed.yaml")
	_, commitErr := own(t, clone, "routes: {}\n")
	require.ErrorIs(t, commitErr, ErrStagedByHand)
	// Unstaged, it is untracked again, holding pao's bytes: pao did not
	// create it, so it is the operator's.
	run(t, clone, "rm", "-q", "--cached", "-f", "managed.yaml")
	head := run(t, clone, "rev-parse", "HEAD")

	_, err := f.Sync(context.Background(), "", "")
	require.NoError(t, err)
	assert.Equal(t, head, run(t, clone, "rev-parse", "HEAD"))
	assert.Empty(t, run(t, origin, "ls-tree", "main", "managed.yaml"))
}

// A tracked file holding an uncommitted change made by hand when pao writes
// it: pao's write is made from what the file holds, so it carries that
// change. Neither the write nor a sync commits it for pao.
func TestAWriteOverAnUncommittedHandEditIsNeverCommittedForPao(t *testing.T) {
	origin, clone, f := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	path := filepath.Join(clone, "managed.yaml")
	require.NoError(t, os.WriteFile(path, []byte("{}\n"), 0o600))
	run(t, clone, "add", "managed.yaml")
	run(t, clone, "commit", "-q", "-m", "managed")
	run(t, clone, "push", "-q", "origin", "main")

	// pao's own earlier write, left uncommitted, is not a hand edit: the
	// next write commits both.
	restore := failCommits(t, clone)
	_, commitErr := own(t, clone, "routes: {}\n")
	require.Error(t, commitErr)
	restore()
	done, commitErr := own(t, clone, "routes: {streams: {}}\n")
	require.NoError(t, commitErr)
	require.Len(t, done, 1)
	pushed := run(t, origin, "rev-parse", "main")
	require.Equal(t, done[0].Commit, pushed)

	// A change made by hand, not staged, then pao's write keeping it.
	require.NoError(t, os.WriteFile(path, []byte("routes: {streams: {}}\n# mine\n"), 0o600))
	head := run(t, clone, "rev-parse", "HEAD")
	done, commitErr = own(t, clone, "routes: {}\n# mine\n")
	require.ErrorIs(t, commitErr, ErrChangedByHand)
	assert.Empty(t, done)
	b, err := os.ReadFile(path)
	require.NoError(t, err, "the write stands")
	assert.Equal(t, "routes: {}\n# mine\n", string(b))
	assert.Equal(t, head, run(t, clone, "rev-parse", "HEAD"), "nothing committed for pao")
	assert.Equal(t, pushed, run(t, origin, "rev-parse", "main"), "nothing pushed")
	_, err = os.Stat(filepath.Join(clone, ".git", ownedName))
	assert.ErrorIs(t, err, os.ErrNotExist, "the write is not recorded for a sync")

	_, err = f.Sync(context.Background(), "", "")
	require.ErrorContains(t, err, "uncommitted changes")
	require.ErrorContains(t, err, "managed.yaml")
	assert.Equal(t, head, run(t, clone, "rev-parse", "HEAD"), "sync committed nothing for pao")
	assert.Equal(t, pushed, run(t, origin, "rev-parse", "main"), "sync pushed nothing")

	// Removed by hand and not committed: pao's write puts the file back,
	// and that is not pao's to commit either.
	run(t, clone, "checkout", "--", "managed.yaml")
	require.NoError(t, os.Remove(path))
	_, commitErr = own(t, clone, "routes: {}\n")
	require.ErrorIs(t, commitErr, ErrChangedByHand)
	assert.Equal(t, head, run(t, clone, "rev-parse", "HEAD"))
}

// editBeforeCommit is a git that, right before each "git commit" runs,
// replaces the clone's managed.yaml with body, as an editor saving between
// pao's check of the file and its commit would.
func editBeforeCommit(t *testing.T, clone, body string) string {
	t.Helper()
	real, err := exec.LookPath("git")
	require.NoError(t, err)
	edit := filepath.Join(t.TempDir(), "edit")
	require.NoError(t, os.WriteFile(edit, []byte(body), 0o600))
	wrapper := filepath.Join(t.TempDir(), "git")
	script := "#!/bin/sh\nfor a in \"$@\"; do if [ \"$a\" = commit ]; then cp '" + edit + "' '" + filepath.Join(clone, "managed.yaml") + "'; break; fi; done\nexec '" + real + "' \"$@\"\n"
	require.NoError(t, os.WriteFile(wrapper, []byte(script), 0o700))
	return wrapper
}

func TestAnEditMadeWhilePaoCommitsItsWriteIsNeverCommitted(t *testing.T) {
	origin, clone, _ := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	path := filepath.Join(clone, "managed.yaml")
	require.NoError(t, os.WriteFile(path, []byte("{}\n"), 0o600))
	run(t, clone, "add", "managed.yaml")
	run(t, clone, "commit", "-q", "-m", "managed")
	run(t, clone, "push", "-q", "origin", "main")
	// Something else staged by hand stays staged and out of pao's commit.
	require.NoError(t, os.WriteFile(filepath.Join(clone, "other.yaml"), []byte("x: 1\n"), 0o600))
	run(t, clone, "add", "other.yaml")

	w := Writes{Git: editBeforeCommit(t, clone, "channels: [] # manual\n")}
	done, commitErr, err := w.Own(context.Background(), path, []byte("routes: {}\n"), "pao: own", func() error {
		return os.WriteFile(path, []byte("routes: {}\n"), 0o600)
	})
	require.NoError(t, err)
	require.NoError(t, commitErr)
	require.Len(t, done, 1)
	assert.True(t, done[0].Pushed)
	assert.Equal(t, "routes: {}", run(t, origin, "show", "main:managed.yaml"), "pao's bytes are committed, not the edit")
	assert.Equal(t, "managed.yaml", run(t, origin, "diff-tree", "--no-commit-id", "--name-only", "-r", "main"), "nothing staged by hand is in pao's commit")
	assert.Equal(t, "A  other.yaml", run(t, clone, "status", "--porcelain", "--", "other.yaml"), "what was staged by hand stays staged")
	assert.Equal(t, "M managed.yaml", run(t, clone, "status", "--porcelain", "--", "managed.yaml"), "the late edit stays an uncommitted change")
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "channels: [] # manual\n", string(b))
}

func TestAnEditMadeWhileSyncCommitsPaosWriteIsNeverCommitted(t *testing.T) {
	origin, clone, f := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	path := filepath.Join(clone, "managed.yaml")
	require.NoError(t, os.WriteFile(path, []byte("{}\n"), 0o600))
	run(t, clone, "add", "managed.yaml")
	run(t, clone, "commit", "-q", "-m", "managed")
	run(t, clone, "push", "-q", "origin", "main")
	pushed := run(t, origin, "rev-parse", "main")

	restore := failCommits(t, clone)
	_, commitErr := own(t, clone, "routes: {}\n")
	require.Error(t, commitErr, "the commit fails; the write is left for sync")
	restore()

	f.Git = editBeforeCommit(t, clone, "channels: [] # manual\n")
	_, err := f.Sync(context.Background(), "", "")
	require.ErrorContains(t, err, "managed.yaml", "the late edit is an uncommitted change sync refuses")
	assert.Equal(t, "routes: {}", run(t, clone, "show", "HEAD:managed.yaml"), "pao's bytes are committed, not the edit")
	assert.Equal(t, pushed, run(t, origin, "rev-parse", "main"), "nothing reaches the remote past the refusal")
	assert.NotContains(t, run(t, origin, "log", "-p", "--all"), "# manual")
	assert.Equal(t, "M managed.yaml", run(t, clone, "status", "--porcelain", "--", "managed.yaml"), "the late edit stays an uncommitted change")
}
