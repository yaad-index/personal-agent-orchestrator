package skills

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func write(t *testing.T, p, s string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
	require.NoError(t, os.WriteFile(p, []byte(s), 0o644))
}

// source is a source with two skill files and the index given.
func source(t *testing.T, index string) string {
	t.Helper()
	dir := t.TempDir()
	write(t, filepath.Join(dir, "lights.md"), "# Lights\n")
	write(t, filepath.Join(dir, "books", "shelve.md"), "# Shelve\n")
	write(t, filepath.Join(dir, IndexFile), index)
	return dir
}

const good = `skills:
  - name: lights
    file: lights.md
    description: Turning lights on and off; read before any light call.
  - name: shelve-books
    file: books/shelve.md
    description: Putting a finished book on the right shelf.
`

func TestAnIndexNamesEachSkillsFileAndWhatItIsFor(t *testing.T) {
	dir := source(t, good)
	x, err := Load(dir)
	require.NoError(t, err)
	s, ok := x.Get("shelve-books")
	require.True(t, ok)
	assert.Equal(t, Skill{Name: "shelve-books", File: "books/shelve.md", Description: "Putting a finished book on the right shelf."}, s)
	assert.Equal(t, filepath.Join(dir, "books", "shelve.md"), x.Path(s))
	_, ok = x.Get("absent")
	assert.False(t, ok)

	x, err = Load(source(t, ""))
	require.NoError(t, err, "an empty index is a source with no skills")
	_, ok = x.Get("lights")
	assert.False(t, ok)
}

func TestAnIndexBreakingAnyRuleIsRefusedWhole(t *testing.T) {
	entry := func(name, file, desc string) string {
		return good + "  - name: " + name + "\n    file: " + file + "\n    description: " + desc + "\n"
	}
	for why, index := range map[string]string{
		"name with capitals":       entry("Lights2", "lights.md", "d"),
		"name with a space":        entry("'a b'", "lights.md", "d"),
		"name starting a hyphen":   entry("-x", "lights.md", "d"),
		"name too long":            entry(strings.Repeat("a", 65), "lights.md", "d"),
		"name twice":               entry("lights", "lights.md", "d"),
		"file outside":             entry("x", "../x.md", "d"),
		"file absolute":            entry("x", "/etc/passwd", "d"),
		"file empty":               entry("x", "''", "d"),
		"file missing":             entry("x", "gone.md", "d"),
		"file is a directory":      entry("x", "books", "d"),
		"file with a backslash":    entry("x", `'books\shelve.md'`, "d"),
		"no description":           entry("x", "lights.md", "''"),
		"blank description":        entry("x", "lights.md", "'  '"),
		"description two lines":    entry("x", "lights.md", `"a\nb"`),
		"description with a tab":   entry("x", "lights.md", `"a\tb"`),
		"description opens a note": entry("x", "lights.md", "'a <!-- b'"),
		"description ends a note":  entry("x", "lights.md", "'a --> b'"),
		"description too long":     entry("x", "lights.md", strings.Repeat("d", MaxDescription+1)),
		"an unknown field":         good + "    tags: [x]\n",
		"not the index's shape":    "skills: lights\n",
	} {
		_, err := Load(source(t, index))
		assert.Error(t, err, why)
	}
	_, err := Load(source(t, entry("x", "lights.md", strings.Repeat("d", MaxDescription))))
	assert.NoError(t, err, "a description of exactly the bound")
}

func TestAFileOutsideTheSourceIsRefusedEvenWhereItExists(t *testing.T) {
	dir := source(t, good+"  - name: x\n    file: ../outside.md\n    description: d\n")
	write(t, filepath.Join(filepath.Dir(dir), "outside.md"), "x")
	_, err := Load(dir)
	assert.ErrorContains(t, err, "must be a path inside the source")

	dir = source(t, good+"  - name: x\n    file: 'books\\shelve.md'\n    description: d\n")
	write(t, filepath.Join(dir, `books\shelve.md`), "a file named with a backslash")
	_, err = Load(dir)
	assert.ErrorContains(t, err, "must be a path inside the source", "a backslash is not taken as a separator on any system")
}

func TestASkillReachedThroughALinkIsRefused(t *testing.T) {
	outside := t.TempDir()
	write(t, filepath.Join(outside, "secret.md"), "x")

	dir := source(t, good+"  - name: x\n    file: secret.md\n    description: d\n")
	require.NoError(t, os.Symlink(filepath.Join(outside, "secret.md"), filepath.Join(dir, "secret.md")))
	_, err := Load(dir)
	assert.ErrorContains(t, err, "is a link")

	dir = source(t, good+"  - name: x\n    file: out/secret.md\n    description: d\n")
	require.NoError(t, os.Symlink(outside, filepath.Join(dir, "out")))
	_, err = Load(dir)
	assert.ErrorContains(t, err, "is a link", "a linked directory on the way")

	dir = source(t, good)
	require.NoError(t, os.Remove(filepath.Join(dir, IndexFile)))
	require.NoError(t, os.Symlink(filepath.Join(outside, "secret.md"), filepath.Join(dir, IndexFile)))
	_, err = Load(dir)
	assert.ErrorContains(t, err, "not a regular file", "the index itself")

	link := filepath.Join(t.TempDir(), "src")
	require.NoError(t, os.Symlink(source(t, good), link))
	_, err = Load(link)
	assert.ErrorContains(t, err, "is a link", "the source itself")
}

func TestASourceIsAnAbsoluteDirectoryWithAnIndex(t *testing.T) {
	_, err := Load("relative/dir")
	assert.ErrorContains(t, err, "absolute")
	_, err = Load(filepath.Join(t.TempDir(), "absent"))
	assert.Error(t, err)
	_, err = Load(t.TempDir())
	assert.Error(t, err, "no index")
	f := filepath.Join(t.TempDir(), "file")
	write(t, f, "x")
	_, err = Load(f)
	assert.ErrorContains(t, err, "not a directory")
}

func TestTooMuchIsRefused(t *testing.T) {
	dir := source(t, good)
	write(t, filepath.Join(dir, "lights.md"), strings.Repeat("x", MaxFile+1))
	_, err := Load(dir)
	assert.ErrorContains(t, err, "larger than")
	write(t, filepath.Join(dir, "lights.md"), strings.Repeat("x", MaxFile))
	_, err = Load(dir)
	assert.NoError(t, err, "a file of exactly the bound")

	write(t, filepath.Join(dir, IndexFile), good+"# "+strings.Repeat("x", MaxIndex)+"\n")
	_, err = Load(dir)
	assert.ErrorContains(t, err, "larger than")

	var b strings.Builder
	b.WriteString("skills:\n")
	for i := 0; i <= MaxSkills; i++ {
		b.WriteString("  - {name: s" + strings.Repeat("x", i%3) + string(rune('a'+i%26)) + "-" + strconv.Itoa(i) + ", file: lights.md, description: d}\n")
	}
	write(t, filepath.Join(dir, IndexFile), b.String())
	_, err = Load(dir)
	assert.ErrorContains(t, err, "more than")
}

func TestASkillIsTakenFromTheFirstLayerThatHasIt(t *testing.T) {
	user, err := Load(source(t, "skills:\n  - {name: lights, file: lights.md, description: mine}\n"))
	require.NoError(t, err)
	global, err := Load(source(t, good))
	require.NoError(t, err)

	ds, missing := Resolve([]string{"lights", "shelve-books", "water"}, user, global)
	require.Len(t, ds, 2)
	assert.Equal(t, "mine", ds[0].Skill.Description, "the user's own over the node's")
	assert.Equal(t, filepath.Join(user.Dir, "lights.md"), ds[0].From)
	assert.Equal(t, "shelve-books", ds[1].Skill.Name)
	assert.Equal(t, filepath.Join(global.Dir, "books", "shelve.md"), ds[1].From, "the rest from the node's")
	assert.Equal(t, []string{"water"}, missing)

	ds, missing = Resolve([]string{"lights"})
	assert.Empty(t, ds)
	assert.Equal(t, []string{"lights"}, missing, "no layers, nothing found")
}

func TestSkillFoldersAreDirectoriesInsideTheSource(t *testing.T) {
	dir := source(t, good)
	require.NoError(t, os.Symlink(filepath.Join(dir, "books"), filepath.Join(dir, "link")))
	for _, folder := range []string{".", "..", "/etc", "lights.md", "link", "link/sub", "missing"} {
		write(t, filepath.Join(dir, IndexFile), good+"    folder: "+folder+"\n")
		_, err := Load(dir)
		assert.ErrorContains(t, err, "folder", folder)
	}
}
