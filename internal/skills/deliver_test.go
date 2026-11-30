package skills

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// deliveries are the named skills of a fresh source, each file holding its
// name.
func deliveries(t *testing.T, names ...string) []Delivery {
	t.Helper()
	src := t.TempDir()
	var out []Delivery
	for _, n := range names {
		write(t, filepath.Join(src, n+".md"), "# "+n+"\n")
		out = append(out, Delivery{Skill: Skill{Name: n, File: n + ".md", Description: "about " + n}, From: filepath.Join(src, n+".md")})
	}
	return out
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	require.NoError(t, err)
	return string(b)
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	require.NoError(t, err)
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}

func TestDeliveringCopiesEachSkillAndListsItInTheInstructionsFile(t *testing.T) {
	wd := t.TempDir()
	write(t, filepath.Join(wd, "CLAUDE.md"), "# Mine\n")
	require.NoError(t, os.Chmod(filepath.Join(wd, "CLAUDE.md"), 0o600))
	ds := deliveries(t, "shelve", "lights")

	got, err := Deliver(wd, "CLAUDE.md", ds)
	require.NoError(t, err)
	assert.True(t, got.Changed)
	assert.NoError(t, got.Block)
	assert.Equal(t, []string{"lights.md", "shelve.md"}, names(t, filepath.Join(wd, Dir)))
	assert.Equal(t, "# shelve\n", read(t, filepath.Join(wd, Dir, "shelve.md")))
	want := "# Mine\n\n" + Block([]Entry{
		{Name: "lights", Description: "about lights", Path: ".pao/skills/lights.md"},
		{Name: "shelve", Description: "about shelve", Path: ".pao/skills/shelve.md"},
	})
	assert.Equal(t, want, read(t, filepath.Join(wd, "CLAUDE.md")), "in order of name")
	fi, err := os.Stat(filepath.Join(wd, "CLAUDE.md"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), fi.Mode().Perm(), "its permissions are kept")

	before, err := os.Stat(filepath.Join(wd, "CLAUDE.md"))
	require.NoError(t, err)
	got, err = Deliver(wd, "CLAUDE.md", ds)
	require.NoError(t, err)
	assert.False(t, got.Changed, "nothing new, nothing written")
	after, err := os.Stat(filepath.Join(wd, "CLAUDE.md"))
	require.NoError(t, err)
	assert.Equal(t, before.ModTime(), after.ModTime())
}

func TestTheSkillsDirectoryHoldsExactlyTheAgentsSkills(t *testing.T) {
	wd := t.TempDir()
	ds := deliveries(t, "shelve", "lights")
	_, err := Deliver(wd, "CLAUDE.md", ds)
	require.NoError(t, err)
	write(t, filepath.Join(wd, Dir, "stray.md"), "left by hand")
	write(t, filepath.Join(wd, Dir, "sub", "x"), "x")
	write(t, filepath.Join(wd, Dir, "lights.md"), "edited by hand")

	got, err := Deliver(wd, "CLAUDE.md", ds[:1])
	require.NoError(t, err)
	assert.True(t, got.Changed)
	assert.Equal(t, []string{"shelve.md"}, names(t, filepath.Join(wd, Dir)), "anything else in it is removed")
	assert.NotContains(t, read(t, filepath.Join(wd, "CLAUDE.md")), "lights")

	_, err = Deliver(wd, "CLAUDE.md", ds)
	require.NoError(t, err)
	assert.Equal(t, "# lights\n", read(t, filepath.Join(wd, Dir, "lights.md")), "a copy edited by hand is put back")

	require.NoError(t, os.Remove(filepath.Join(wd, Dir, "lights.md")))
	write(t, filepath.Join(wd, Dir, "lights.md", "inside"), "a directory where the copy goes")
	_, err = Deliver(wd, "CLAUDE.md", ds)
	require.NoError(t, err)
	assert.Equal(t, "# lights\n", read(t, filepath.Join(wd, Dir, "lights.md")), "a directory of the copy's name is replaced by the copy")
}

func TestAnAgentWithNoSkillsHasNoBlockAndNoSkillsDirectory(t *testing.T) {
	wd := t.TempDir()
	got, err := Deliver(wd, "CLAUDE.md", nil)
	require.NoError(t, err)
	assert.False(t, got.Changed)
	assert.NoFileExists(t, filepath.Join(wd, "CLAUDE.md"), "no file is made for no skills")
	assert.NoDirExists(t, filepath.Join(wd, ".pao"))

	write(t, filepath.Join(wd, "CLAUDE.md"), "# Mine\n")
	_, err = Deliver(wd, "CLAUDE.md", deliveries(t, "lights"))
	require.NoError(t, err)
	got, err = Deliver(wd, "CLAUDE.md", nil)
	require.NoError(t, err)
	assert.True(t, got.Changed)
	assert.Equal(t, "# Mine\n", read(t, filepath.Join(wd, "CLAUDE.md")), "the block goes, the rest is as it was")
	assert.NoDirExists(t, filepath.Join(wd, Dir))
	assert.NoDirExists(t, filepath.Join(wd, ".pao"))

	_, err = Deliver(wd, "CLAUDE.md", deliveries(t, "lights"))
	require.NoError(t, err)
	write(t, filepath.Join(wd, ".pao", "other"), "not pao's skills")
	_, err = Deliver(wd, "CLAUDE.md", nil)
	require.NoError(t, err)
	assert.NoDirExists(t, filepath.Join(wd, Dir))
	assert.FileExists(t, filepath.Join(wd, ".pao", "other"), ".pao is kept while something else is in it")
}

func TestAnInstructionsFileIsCreatedWithItsDirectories(t *testing.T) {
	wd := t.TempDir()
	_, err := Deliver(wd, "docs/AGENTS.md", deliveries(t, "lights"))
	require.NoError(t, err)
	assert.Contains(t, read(t, filepath.Join(wd, "docs", "AGENTS.md")), "`lights`")
}

func TestDelimitersPaoDidNotWriteLeaveTheFileButNotTheSkills(t *testing.T) {
	wd := t.TempDir()
	broken := "# Mine\n" + BlockBegin + "\nhalf\n"
	write(t, filepath.Join(wd, "CLAUDE.md"), broken)
	got, err := Deliver(wd, "CLAUDE.md", deliveries(t, "lights"))
	require.NoError(t, err)
	assert.ErrorIs(t, got.Block, ErrDelimiters)
	assert.True(t, got.Changed, "the skills directory was still brought up to date")
	assert.Equal(t, broken, read(t, filepath.Join(wd, "CLAUDE.md")))
	assert.Equal(t, []string{"lights.md"}, names(t, filepath.Join(wd, Dir)))
}

func TestALinkIsNeverFollowedToWrite(t *testing.T) {
	outside := t.TempDir()
	ds := deliveries(t, "lights")

	wd := t.TempDir()
	require.NoError(t, os.Symlink(outside, filepath.Join(wd, ".pao")))
	_, err := Deliver(wd, "CLAUDE.md", ds)
	assert.ErrorContains(t, err, "is not a directory pao may write")
	assert.Empty(t, names(t, outside))

	wd = t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(wd, ".pao"), 0o755))
	require.NoError(t, os.Symlink(outside, filepath.Join(wd, Dir)))
	_, err = Deliver(wd, "CLAUDE.md", ds)
	assert.ErrorContains(t, err, "is not a directory pao may write")
	assert.Empty(t, names(t, outside))

	wd = t.TempDir()
	target := filepath.Join(outside, "theirs.md")
	write(t, target, "theirs\n")
	require.NoError(t, os.Symlink(target, filepath.Join(wd, "CLAUDE.md")))
	got, err := Deliver(wd, "CLAUDE.md", ds)
	require.NoError(t, err)
	assert.ErrorContains(t, got.Block, "not a regular file")
	assert.Equal(t, "theirs\n", read(t, target), "the file a link points at is untouched")

	wd = t.TempDir()
	require.NoError(t, os.Symlink(outside, filepath.Join(wd, "docs")))
	got, err = Deliver(wd, "docs/AGENTS.md", ds)
	require.NoError(t, err)
	assert.ErrorContains(t, got.Block, "is not a directory pao may write in")
	assert.NoFileExists(t, filepath.Join(outside, "AGENTS.md"))
}

func TestASkillsFileThatIsNoLongerRegularIsNotCopied(t *testing.T) {
	ds := deliveries(t, "lights")
	require.NoError(t, os.Remove(ds[0].From))
	require.NoError(t, os.Symlink("/etc/hostname", ds[0].From))
	_, err := Deliver(t.TempDir(), "CLAUDE.md", ds)
	assert.ErrorContains(t, err, "not a regular file")
}
