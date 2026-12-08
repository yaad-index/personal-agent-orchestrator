//go:build unix

package workfile

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWithinIsTheAgentsOwnFilesThroughEveryLinkAndNothingElse(t *testing.T) {
	base := t.TempDir()
	wd := filepath.Join(base, "wd")
	out := filepath.Join(base, "outside")
	require.NoError(t, os.MkdirAll(filepath.Join(wd, "src"), 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(wd, ".claude"), 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(wd, ".git", "hooks"), 0o700))
	require.NoError(t, os.MkdirAll(out, 0o700))
	write := func(p string) { require.NoError(t, os.WriteFile(p, []byte("x"), 0o600)) }
	write(filepath.Join(wd, "src", "a.go"))
	write(filepath.Join(out, "secret"))
	require.NoError(t, os.Symlink(out, filepath.Join(wd, "away")))
	require.NoError(t, os.Symlink(filepath.Join(out, "secret"), filepath.Join(wd, "secret-link")))
	require.NoError(t, os.Symlink(filepath.Join(wd, "src"), filepath.Join(wd, "here")))
	require.NoError(t, os.Symlink(filepath.Join(base, "nowhere", "dir"), filepath.Join(wd, "dangling-dir")))
	require.NoError(t, os.Symlink(filepath.Join(out, "new-file"), filepath.Join(wd, "dangling-file")))
	require.NoError(t, os.Link(filepath.Join(out, "secret"), filepath.Join(wd, "hard")))
	require.NoError(t, syscall.Mkfifo(filepath.Join(wd, "fifo"), 0o600))
	kept := []string{".claude"}

	for _, c := range []struct {
		path string
		want bool
		why  string
	}{
		{filepath.Join(wd, "src", "a.go"), true, "an existing file"},
		{filepath.Join(wd, "new.txt"), true, "a new file"},
		{filepath.Join(wd, "deep", "er", "new.txt"), true, "a new file in new directories"},
		{filepath.Join(wd, "here", "a.go"), true, "through a link that stays inside"},
		{filepath.Join(wd, "here", "b.go"), true, "a new file through a link that stays inside"},
		{filepath.Join(wd, "away", "secret"), false, "through a directory link out"},
		{filepath.Join(wd, "away", "new.txt"), false, "a new file under a directory link out"},
		{filepath.Join(wd, "away", "deeper", "new.txt"), false, "a new file deep under a directory link out"},
		{filepath.Join(wd, "secret-link"), false, "a file link out"},
		{filepath.Join(wd, "dangling-dir", "x.txt"), false, "under a link to nowhere"},
		{filepath.Join(wd, "dangling-file"), false, "a link to a file not there yet, outside"},
		{filepath.Join(wd, "hard"), false, "a second name of a file outside"},
		{filepath.Join(wd, "fifo"), false, "not a regular file"},
		{filepath.Join(wd, "src"), false, "a directory"},
		{filepath.Join(wd, "..", "outside", "secret"), false, "dot-dot out"},
		{filepath.Join(wd, "src", "..", "..", "outside", "new"), false, "dot-dot out from deeper"},
		{wd + "-sibling" + string(filepath.Separator) + "f", false, "a sibling sharing the prefix"},
		{wd, false, "the workdir itself"},
		{filepath.Join(wd, ".claude", "settings.json"), false, "the backend's own settings"},
		{filepath.Join(wd, "src", ".claude", "settings.json"), false, "a backend directory anywhere"},
		{filepath.Join(wd, ".git", "hooks", "pre-commit"), false, "git's hooks"},
		{"src/a.go", false, "a relative path"},
		{"", false, "no path"},
	} {
		assert.Equal(t, c.want, Within(wd, c.path, kept), "%s: %s", c.why, c.path)
	}
	assert.False(t, Within("", filepath.Join(wd, "src", "a.go"), kept), "no workdir")
	assert.False(t, Within(filepath.Join(base, "gone"), filepath.Join(base, "gone", "f"), kept), "a workdir that is not there")
}

func TestWithinFollowsAWorkdirThatIsItselfALink(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "real")
	require.NoError(t, os.MkdirAll(real, 0o700))
	require.NoError(t, os.Symlink(real, filepath.Join(base, "wd")))
	assert.True(t, Within(filepath.Join(base, "wd"), filepath.Join(base, "wd", "f.txt"), nil))
	assert.True(t, Within(filepath.Join(base, "wd"), filepath.Join(real, "f.txt"), nil), "named by where it really is")
}
