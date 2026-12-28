package configsync

import (
	"context"
	"os"
	"path/filepath"
	"testing"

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
	commit, err := w.Ready(ctx, paths)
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
	commit, err := w.Ready(ctx, []string{f.Config})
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
	_, err := Writes{}.Ready(ctx, []string{f.Config})
	require.ErrorContains(t, err, "uncommitted changes")
	_, err = Writes{}.Ready(ctx, []string{filepath.Join(clone, "other.yaml")})
	require.NoError(t, err, "only the files the change writes must be clean")

	run(t, clone, "checkout", "-q", "pao.yaml")
	run(t, clone, "checkout", "-q", "--detach")
	_, err = Writes{}.Ready(ctx, []string{f.Config})
	require.ErrorContains(t, err, "pinned")
}

func TestAFileInNoWorkingTreeIsLeftOut(t *testing.T) {
	dir := t.TempDir()
	// A git repository above the temporary directory is not the file's.
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
	commit, err := Writes{}.Ready(context.Background(), []string{filepath.Join(dir, "pao.yaml")})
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
	files, err := w.Ready(ctx, []string{f.Config})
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
