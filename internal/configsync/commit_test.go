package configsync

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAWriteIsCommittedAndPushedLeavingTheFolderClean(t *testing.T) {
	origin, clone, f := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	require.NoError(t, os.WriteFile(filepath.Join(clone, ".gitignore"), []byte("secret.yaml\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(clone, "local.yaml"), []byte("mine\n"), 0o600))
	run(t, clone, "add", ".gitignore")
	run(t, clone, "commit", "-q", "-m", "ignore")
	run(t, clone, "push", "-q", "origin", "main")

	paths := []string{f.Config, filepath.Join(clone, "secret.yaml"), filepath.Join(clone, "local.yaml"), filepath.Join(clone, "profiles", "new.yaml")}
	w := Writes{}
	ctx := context.Background()
	commit, err := w.Ready(ctx, paths, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{f.Config, filepath.Join(clone, "profiles", "new.yaml")}, commit,
		"an ignored file and one there already untracked are not committed")

	for _, p := range paths {
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
		require.NoError(t, os.WriteFile(p, []byte("good2\n"), 0o600))
	}
	done, err := w.Commit(ctx, commit, "pao: an agent's change")
	require.NoError(t, err)
	require.Len(t, done, 1)
	assert.True(t, done[0].Pushed)
	assert.Equal(t, "origin", done[0].Remote)
	assert.Equal(t, "main", done[0].Branch)
	assert.Equal(t, done[0].Commit, run(t, origin, "rev-parse", "main"))
	assert.Empty(t, run(t, clone, "status", "--porcelain", "--untracked-files=no"))
	assert.Equal(t, "?? local.yaml", run(t, clone, "status", "--porcelain"))

	res, err := f.Sync(ctx, "", "")
	require.NoError(t, err, "sync keeps working after an agent's write")
	assert.False(t, res.Changed)
}

func TestAFailedPushKeepsTheCommitAndSyncPushesIt(t *testing.T) {
	origin, clone, f := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	good := run(t, clone, "remote", "get-url", "origin")
	run(t, clone, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone"))

	w := Writes{}
	ctx := context.Background()
	commit, err := w.Ready(ctx, []string{f.Config}, nil)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(f.Config, []byte("good2"), 0o600))
	done, err := w.Commit(ctx, commit, "pao: an agent's change")
	require.NoError(t, err)
	require.Len(t, done, 1)
	assert.False(t, done[0].Pushed)
	require.Error(t, done[0].PushErr)
	assert.Empty(t, run(t, clone, "status", "--porcelain", "--untracked-files=no"))

	run(t, clone, "remote", "set-url", "origin", good)
	res, err := f.Sync(ctx, "", "")
	require.NoError(t, err)
	assert.True(t, res.Pushed)
	assert.Equal(t, done[0].Commit, res.Current)
	assert.Equal(t, done[0].Commit, run(t, origin, "rev-parse", "main"))
}

// A tag named like the branch makes "symbolic-ref --short" answer
// "heads/main"; the write and the sync must still push refs/heads/main.
func TestATagNamedLikeTheBranchDoesNotChangeWhereItIsPushed(t *testing.T) {
	origin, clone, f := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	run(t, clone, "tag", "main")
	w := Writes{}
	ctx := context.Background()

	commit, err := w.Ready(ctx, []string{f.Config}, nil)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(f.Config, []byte("good2"), 0o600))
	done, err := w.Commit(ctx, commit, "pao: an agent's change")
	require.NoError(t, err)
	require.Len(t, done, 1)
	require.NoError(t, done[0].PushErr)
	assert.True(t, done[0].Pushed)
	assert.Equal(t, "main", done[0].Branch)
	assert.Equal(t, done[0].Commit, run(t, origin, "rev-parse", "refs/heads/main"))

	good := run(t, clone, "remote", "get-url", "origin")
	run(t, clone, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone"))
	commit, err = w.Ready(ctx, []string{f.Config}, nil)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(f.Config, []byte("good3"), 0o600))
	done, err = w.Commit(ctx, commit, "pao: another change")
	require.NoError(t, err)
	require.Len(t, done, 1)
	assert.False(t, done[0].Pushed)

	run(t, clone, "remote", "set-url", "origin", good)
	res, err := f.Sync(ctx, "", "")
	require.NoError(t, err)
	assert.True(t, res.Pushed)
	assert.Equal(t, done[0].Commit, run(t, origin, "rev-parse", "refs/heads/main"))
	assert.NotContains(t, run(t, origin, "for-each-ref", "--format=%(refname)", "refs/heads/"), "refs/heads/heads/")
}

func TestAFailedFirstPushOfANewBranchIsPublishedBySync(t *testing.T) {
	origin, clone, f := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	run(t, clone, "switch", "-q", "-c", "local-only")
	good := run(t, clone, "remote", "get-url", "origin")
	run(t, clone, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone"))

	w := Writes{}
	ctx := context.Background()
	files, err := w.Ready(ctx, []string{f.Config}, nil)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(f.Config, []byte("good2"), 0o600))
	done, err := w.Commit(ctx, files, "pao: an agent's change")
	require.NoError(t, err)
	require.Len(t, done, 1)
	require.Error(t, done[0].PushErr)

	run(t, clone, "remote", "set-url", "origin", good)
	res, err := f.Sync(ctx, "", "")
	require.NoError(t, err, "a validated branch the remote lacks is published")
	assert.True(t, res.Pushed)
	assert.Equal(t, done[0].Commit, res.Current)
	assert.Equal(t, done[0].Commit, run(t, origin, "rev-parse", "local-only"))
}

func TestASingleBranchCloneStillSeesTheBranchItPublished(t *testing.T) {
	origin, clone, f := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	// A fetch refspec that covers only main, as a single-branch clone has.
	run(t, clone, "config", "remote.origin.fetch", "+refs/heads/main:refs/remotes/origin/main")
	run(t, clone, "switch", "-q", "-c", "local-only")
	good := run(t, clone, "remote", "get-url", "origin")
	run(t, clone, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone"))

	w := Writes{}
	ctx := context.Background()
	files, err := w.Ready(ctx, []string{f.Config}, nil)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(f.Config, []byte("good2"), 0o600))
	done, err := w.Commit(ctx, files, "pao: an agent's change")
	require.NoError(t, err)
	require.Len(t, done, 1)
	require.Error(t, done[0].PushErr)

	run(t, clone, "remote", "set-url", "origin", good)
	res, err := f.Sync(ctx, "", "")
	require.NoError(t, err, "the published branch is fetched by name")
	assert.True(t, res.Pushed)
	assert.Equal(t, done[0].Commit, res.Current)
	assert.Equal(t, done[0].Commit, run(t, origin, "rev-parse", "local-only"))

	// The branch is on the remote now, though the refspec leaves it out: a
	// later sync takes the remote's tip, never treating it as a new branch.
	run(t, origin, "switch", "-q", "local-only")
	next := commit(t, origin, "good3")
	res, err = f.Sync(ctx, "", "")
	require.NoError(t, err)
	assert.False(t, res.Pushed)
	assert.Equal(t, next, res.Current)
}

func TestSyncDoesNotPublishANewBranchThatDoesNotValidate(t *testing.T) {
	origin, clone, f := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	run(t, clone, "switch", "-q", "-c", "local-only")
	commit(t, clone, "bad")
	_, err := f.Sync(context.Background(), "", "")
	require.ErrorContains(t, err, "does not validate")
	_, err = Writes{}.run(context.Background(), origin, nil, "rev-parse", "--verify", "-q", "refs/heads/local-only")
	require.Error(t, err, "nothing that does not validate is pushed")
}

func TestSyncStillRefusesADivergedFolder(t *testing.T) {
	origin, clone, f := setup(t)
	commit(t, origin, "good2")
	before := commit(t, clone, "good3")
	_, err := f.Sync(context.Background(), "", "")
	require.ErrorContains(t, err, "cannot fast-forward")
	assert.Equal(t, before, run(t, clone, "rev-parse", "HEAD"))
}

func TestReadyRefusesAPinnedOrDirtyFolder(t *testing.T) {
	_, clone, f := setup(t)
	ctx := context.Background()
	require.NoError(t, os.WriteFile(f.Config, []byte("edited by hand"), 0o600))
	_, err := Writes{}.Ready(ctx, []string{f.Config}, nil)
	require.ErrorContains(t, err, "uncommitted changes")
	_, err = Writes{}.Ready(ctx, []string{filepath.Join(clone, "other.yaml")}, nil)
	require.NoError(t, err, "only the files the change writes must be clean")

	run(t, clone, "checkout", "-q", "pao.yaml")
	run(t, clone, "checkout", "-q", "--detach")
	_, err = Writes{}.Ready(ctx, []string{f.Config}, nil)
	require.ErrorContains(t, err, "pinned")

	// A file written outside the folder, with the folder guarded: the pin
	// still refuses, and only the written file would be committed.
	outside := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(outside))
	external := filepath.Join(outside, "draft.yaml")
	_, err = Writes{}.Ready(ctx, []string{external}, []string{external, f.Config})
	require.ErrorContains(t, err, "pinned", "the guarded folder is checked though nothing is written there")
	run(t, clone, "checkout", "-q", "main")
	require.NoError(t, os.WriteFile(f.Config, []byte("edited by hand"), 0o600))
	commit, err := Writes{}.Ready(ctx, []string{external}, []string{external, f.Config})
	require.NoError(t, err, "a guarded file not written need not be clean")
	assert.Empty(t, commit)
}

func TestAFileInNoWorkingTreeIsLeftOut(t *testing.T) {
	dir := t.TempDir()
	// A git repository above the temporary directory is not the file's.
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
	commit, err := Writes{}.Ready(context.Background(), []string{filepath.Join(dir, "pao.yaml")}, nil)
	require.NoError(t, err)
	assert.Empty(t, commit)
}

func TestSyncRetriesThePushOnTheRemoteTheWriteUsed(t *testing.T) {
	team, clone, f := setup(t)
	run(t, team, "config", "receive.denyCurrentBranch", "ignore")
	other := filepath.Join(t.TempDir(), "other.git")
	run(t, clone, "clone", "-q", "--bare", team, other)
	start := run(t, other, "rev-parse", "main")
	run(t, clone, "remote", "rename", "origin", "team")
	run(t, clone, "remote", "add", "origin", other)
	run(t, clone, "fetch", "-q", "origin")
	require.Equal(t, "team", run(t, clone, "config", "branch.main.remote"))
	good := run(t, clone, "remote", "get-url", "team")
	run(t, clone, "remote", "set-url", "team", filepath.Join(t.TempDir(), "gone"))

	w := Writes{}
	ctx := context.Background()
	files, err := w.Ready(ctx, []string{f.Config}, nil)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(f.Config, []byte("good2"), 0o600))
	done, err := w.Commit(ctx, files, "pao: an agent's change")
	require.NoError(t, err)
	require.Len(t, done, 1)
	assert.Equal(t, "team", done[0].Remote)
	require.Error(t, done[0].PushErr)

	run(t, clone, "remote", "set-url", "team", good)
	res, err := f.Sync(ctx, "", "")
	require.NoError(t, err)
	assert.True(t, res.Pushed)
	assert.Equal(t, done[0].Commit, run(t, team, "rev-parse", "main"))
	assert.Equal(t, start, run(t, other, "rev-parse", "main"), "the other remote is left alone")
}

func TestAWorkingTreeGitCannotReadIsAnErrorNotSkipped(t *testing.T) {
	_, clone, f := setup(t)
	ctx := context.Background()
	missing := Writes{Git: filepath.Join(t.TempDir(), "no-git")}
	_, err := missing.Ready(ctx, []string{f.Config}, nil)
	require.ErrorContains(t, err, "git cannot read", "no git binary")
	_, err = missing.Commit(ctx, []string{f.Config}, "pao: an agent's change")
	require.Error(t, err)
	_, err = missing.Lock(ctx, []string{f.Config})
	require.Error(t, err)

	// git refusing a folder owned by another user, as it does without a
	// safe.directory entry for it.
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_TEST_ASSUME_DIFFERENT_OWNER", "1")
	_, err = Writes{}.Ready(ctx, []string{f.Config}, nil)
	require.ErrorContains(t, err, "git cannot read", "dubious ownership")
	_, err = Writes{}.Ready(ctx, []string{filepath.Join(clone, "profiles", "new.yaml")}, nil)
	require.ErrorContains(t, err, "git cannot read", "a file not there yet")
}

func TestSyncWaitsForAnAgentsWriteAndCommit(t *testing.T) {
	origin, _, f := setup(t)
	tip := commit(t, origin, "good2")
	ctx := context.Background()
	unlock, err := Writes{}.Lock(ctx, []string{f.Config})
	require.NoError(t, err)
	short, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	_, err = f.Sync(short, "", "")
	cancel()
	require.ErrorContains(t, err, "busy")
	short, cancel = context.WithTimeout(ctx, 200*time.Millisecond)
	_, err = f.Rollback(short, "HEAD")
	cancel()
	require.ErrorContains(t, err, "busy")

	unlock()
	res, err := f.Sync(ctx, "", "")
	require.NoError(t, err)
	assert.Equal(t, tip, res.Current)
}

func TestAWriteAndSyncUseTheBranchTheFolderTracks(t *testing.T) {
	origin, clone, f := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	run(t, origin, "branch", "live")
	run(t, clone, "fetch", "-q", "origin")
	run(t, clone, "branch", "-q", "--set-upstream-to=origin/live", "main")
	start := run(t, origin, "rev-parse", "main")

	w := Writes{}
	ctx := context.Background()
	files, err := w.Ready(ctx, []string{f.Config}, nil)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(f.Config, []byte("good2"), 0o600))
	done, err := w.Commit(ctx, files, "pao: an agent's change")
	require.NoError(t, err)
	require.Len(t, done, 1)
	require.NoError(t, done[0].PushErr)
	assert.Equal(t, done[0].Commit, run(t, origin, "rev-parse", "live"), "pushed to the tracked branch")
	assert.Equal(t, "live", done[0].Upstream, "the branch it was pushed to is reported")
	assert.Equal(t, start, run(t, origin, "rev-parse", "main"), "not to a branch of the same name")

	tip := commit(t, origin, "good3") // on origin's checked-out main, which the folder does not follow
	res, err := f.Sync(ctx, "", "")
	require.NoError(t, err)
	assert.False(t, res.Changed)
	assert.NotEqual(t, tip, res.Current)
}

func TestLinkedWorktreesOfOneRepoTakeTheLockOnce(t *testing.T) {
	_, clone, f := setup(t)
	linked := filepath.Join(t.TempDir(), "profiles")
	run(t, clone, "worktree", "add", "-q", "-b", "profiles", linked)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	unlock, err := Writes{}.Lock(ctx, []string{f.Config, filepath.Join(linked, "new.yaml")})
	require.NoError(t, err, "the second worktree shares the first one's lock file")

	short, cancelShort := context.WithTimeout(context.Background(), 200*time.Millisecond)
	_, err = f.Sync(short, "", "")
	cancelShort()
	require.ErrorContains(t, err, "busy", "the shared lock is still held")
	unlock()
	_, err = f.Sync(ctx, "", "")
	require.NoError(t, err)
}

func TestABranchFollowingALocalBranchIsNotPushedToOrigin(t *testing.T) {
	origin, clone, f := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	run(t, clone, "branch", "-q", "live")
	run(t, clone, "branch", "-q", "--set-upstream-to=live", "main")
	require.Equal(t, ".", run(t, clone, "config", "branch.main.remote"))
	start := run(t, origin, "rev-parse", "main")

	w := Writes{}
	ctx := context.Background()
	files, err := w.Ready(ctx, []string{f.Config}, nil)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(f.Config, []byte("good2"), 0o600))
	done, err := w.Commit(ctx, files, "pao: an agent's change")
	require.NoError(t, err)
	require.Len(t, done, 1)
	assert.Empty(t, done[0].Remote, "a local upstream is not a remote, and origin is not used in its place")
	assert.False(t, done[0].Pushed)
	assert.NoError(t, done[0].PushErr)
	assert.Equal(t, start, run(t, origin, "rev-parse", "main"), "origin is left alone")

	_, err = f.Sync(ctx, "", "")
	require.Error(t, err, "a default sync refuses rather than pushing to origin")
	assert.Equal(t, start, run(t, origin, "rev-parse", "main"), "origin is still left alone")
}

func TestAFileNamedLikeAGlobIsTakenLiterally(t *testing.T) {
	origin, clone, f := setup(t)
	run(t, origin, "config", "receive.denyCurrentBranch", "ignore")
	glob := filepath.Join(clone, "profiles[1]")
	plain := filepath.Join(clone, "profiles1")
	require.NoError(t, os.MkdirAll(glob, 0o700))
	require.NoError(t, os.MkdirAll(plain, 0o700))
	for _, p := range []string{filepath.Join(plain, "a.yaml"), filepath.Join(plain, "b.yaml"), filepath.Join(glob, "b.yaml")} {
		require.NoError(t, os.WriteFile(p, []byte("tracked\n"), 0o600))
	}
	run(t, clone, "add", "--", "profiles1/a.yaml", "profiles1/b.yaml", ":(literal)profiles[1]/b.yaml")
	run(t, clone, "commit", "-q", "-m", "profiles")
	run(t, clone, "push", "-q", "origin", "main")
	// A local-only file named like the glob of a tracked one, and a local
	// change to a tracked file the glob of a written one would match.
	local := filepath.Join(glob, "a.yaml")
	require.NoError(t, os.WriteFile(local, []byte("local only\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(plain, "b.yaml"), []byte("local change\n"), 0o600))

	written := filepath.Join(glob, "b.yaml")
	w := Writes{}
	ctx := context.Background()
	commit, err := w.Ready(ctx, []string{f.Config, local, written}, nil)
	require.NoError(t, err, "a change to another file is not taken for one to a written file")
	assert.Equal(t, []string{f.Config, written}, commit,
		"a file there already untracked is not committed because a tracked one matches its name as a glob")

	require.NoError(t, os.WriteFile(f.Config, []byte("good2\n"), 0o600))
	require.NoError(t, os.WriteFile(local, []byte("local only 2\n"), 0o600))
	require.NoError(t, os.WriteFile(written, []byte("written\n"), 0o600))
	done, err := w.Commit(ctx, commit, "pao: an agent's change")
	require.NoError(t, err)
	require.Len(t, done, 1)
	require.True(t, done[0].Pushed)

	files := run(t, origin, "ls-tree", "-r", "--name-only", "main")
	assert.NotContains(t, files, "profiles[1]/a.yaml", "the local-only file is not published")
	assert.Equal(t, "written", run(t, origin, "show", "main:profiles[1]/b.yaml"))
	assert.Equal(t, "tracked", run(t, origin, "show", "main:profiles1/b.yaml"), "the unrelated local change is not committed")
	assert.Equal(t, "M profiles1/b.yaml\n?? profiles[1]/a.yaml", run(t, clone, "status", "--porcelain"))
}
