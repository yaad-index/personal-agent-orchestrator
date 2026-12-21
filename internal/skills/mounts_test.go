package skills

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An agent's mounted folders are listed with each one's mode, and its memory
// folder, in a block of their own (ADR-0121 point 5).
func TestTheMountsBlockListsEachFolderItsModeAndTheMemory(t *testing.T) {
	assert.Empty(t, MountsBlock(nil, "x"), "no mounts, no block")
	assert.Equal(t, "<!-- pao:mounts:begin -->\n"+blockNote+"\n\n"+mountsLead+"\n\n"+
		"- `data/`: read-write\n"+
		"- `ref/docs/`: read-only\n"+
		"- `shared/`: read-write, shared: other agents may write it at the same time\n"+
		"\nYour memory is kept in `data/notes/`, inside a mounted folder, so it outlives this working directory.\n"+
		"\n<!-- pao:mounts:end -->\n",
		MountsBlock([]MountEntry{{Path: "data", Write: true}, {Path: "ref/docs"}, {Path: "shared", Write: true, Concurrent: true}}, "data/notes"))
	assert.NotContains(t, MountsBlock([]MountEntry{{Path: "ref"}}, ""), "memory")
}

// The mounts block and the skills block live side by side, each rewritten
// without touching the other or the operator's text.
func TestTheMountsBlockSitsBesideTheSkillsBlock(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "CLAUDE.md")
	require.NoError(t, os.WriteFile(file, []byte("# Mine\n"), 0o600))
	skills := Block([]Entry{{Name: "s", Description: "d", Path: Dir + "/s.md"}})
	_, err := writeBlock(dir, "CLAUDE.md", skills)
	require.NoError(t, err)
	wrote, err := WriteMounts(dir, "CLAUDE.md", MountsBlock([]MountEntry{{Path: "data", Write: true}}, ""))
	require.NoError(t, err)
	assert.True(t, wrote)
	mounts := MountsBlock([]MountEntry{{Path: "ref"}}, "")
	_, err = WriteMounts(dir, "CLAUDE.md", mounts)
	require.NoError(t, err)
	b, err := os.ReadFile(file)
	require.NoError(t, err)
	assert.Equal(t, "# Mine\n\n"+skills+"\n"+mounts, string(b))
	wrote, err = WriteMounts(dir, "CLAUDE.md", mounts)
	require.NoError(t, err)
	assert.False(t, wrote, "written only when it would change")

	_, err = WriteMounts(dir, "CLAUDE.md", "")
	require.NoError(t, err)
	b, err = os.ReadFile(file)
	require.NoError(t, err)
	assert.Equal(t, "# Mine\n\n"+skills, string(b), "no mounts: the block is taken away, the skills stay")
}
