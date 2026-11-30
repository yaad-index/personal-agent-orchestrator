package skills

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var two = []Entry{
	{Name: "lights", Description: "Turning lights on and off.", Path: ".pao/skills/lights.md"},
	{Name: "shelve", Description: "Shelving a finished book.", Path: ".pao/skills/shelve.md"},
}

func TestTheBlockListsEachSkillBetweenItsDelimiters(t *testing.T) {
	b := Block(two)
	assert.True(t, strings.HasPrefix(b, BlockBegin+"\n"))
	assert.True(t, strings.HasSuffix(b, "\n"+BlockEnd+"\n"))
	assert.Contains(t, b, "- `lights` (.pao/skills/lights.md): Turning lights on and off.\n- `shelve` (.pao/skills/shelve.md): Shelving a finished book.\n")
	assert.Contains(t, b, "read its file")
	assert.Equal(t, 1, strings.Count(b, BlockBegin))
	assert.Equal(t, 1, strings.Count(b, BlockEnd))
	assert.Empty(t, Block(nil))
}

func TestABlockIsAppendedAfterABlankLineAndReplacedInPlace(t *testing.T) {
	mine := "# My agent\n\nBe brief.\n"
	got, err := Rewrite([]byte(mine), Block(two))
	require.NoError(t, err)
	assert.Equal(t, mine+"\n"+Block(two), string(got))

	again, err := Rewrite(got, Block(two))
	require.NoError(t, err)
	assert.Equal(t, string(got), string(again), "the same block twice changes nothing")

	edited := strings.Replace(string(got), "Be brief.", "Be very brief.", 1) + "\n## After\n"
	one, err := Rewrite([]byte(edited), Block(two[:1]))
	require.NoError(t, err)
	assert.Equal(t, "# My agent\n\nBe very brief.\n\n"+Block(two[:1])+"\n## After\n", string(one), "only the block changes; what is around it is kept")

	hand := strings.Replace(string(got), "Turning lights", "Someone typed here: Turning lights", 1)
	back, err := Rewrite([]byte(hand), Block(two))
	require.NoError(t, err)
	assert.Equal(t, string(got), string(back), "an edit inside the block is replaced")
}

func TestABlockIsRemovedWithTheBlankLineBeforeIt(t *testing.T) {
	mine := "# My agent\n\nBe brief.\n"
	with, err := Rewrite([]byte(mine), Block(two))
	require.NoError(t, err)
	without, err := Rewrite(with, "")
	require.NoError(t, err)
	assert.Equal(t, mine, string(without), "back to the file as it was")

	with, err = Rewrite([]byte(mine+"\n"+Block(two)+"\n## After\n"), "")
	require.NoError(t, err)
	assert.Equal(t, mine+"\n## After\n", string(with))

	none, err := Rewrite([]byte(mine), "")
	require.NoError(t, err)
	assert.Equal(t, mine, string(none), "no block, none wanted: unchanged")
}

func TestANewOrUnterminatedFileGetsTheBlockOnItsOwnLines(t *testing.T) {
	got, err := Rewrite(nil, Block(two))
	require.NoError(t, err)
	assert.Equal(t, Block(two), string(got), "an empty file holds the block alone")
	back, err := Rewrite(got, "")
	require.NoError(t, err)
	assert.Empty(t, back)

	got, err = Rewrite([]byte("no newline"), Block(two))
	require.NoError(t, err)
	assert.Equal(t, "no newline\n\n"+Block(two), string(got), "the last line is ended so the block starts on its own")
}

func TestDelimitersPaoDidNotWriteAreLeftAlone(t *testing.T) {
	b, e := BlockBegin+"\n", BlockEnd+"\n"
	for why, file := range map[string]string{
		"an opening line alone":    "x\n" + b + "y\n",
		"a closing line alone":     "x\n" + e,
		"a closing line first":     e + b,
		"two opening lines":        b + b + e,
		"two pairs":                b + e + b + e,
		"two closing lines":        b + e + e,
		"a closing line, then one": e + b + e,
	} {
		_, err := Rewrite([]byte(file), Block(two))
		assert.ErrorIs(t, err, ErrDelimiters, why)
		_, err = Rewrite([]byte(file), "")
		assert.ErrorIs(t, err, ErrDelimiters, why+", when removing too")
	}
	got, err := Rewrite([]byte("x "+BlockBegin+" y\n"), Block(two))
	require.NoError(t, err, "a delimiter inside a line is text, not a delimiter")
	assert.Equal(t, "x "+BlockBegin+" y\n\n"+Block(two), string(got))

	crlf := "a\r\n" + BlockBegin + "\r\nold\r\n" + BlockEnd + "\r\nb\r\n"
	got, err = Rewrite([]byte(crlf), Block(two))
	require.NoError(t, err)
	assert.Equal(t, "a\r\n"+Block(two)+"b\r\n", string(got), "a file with CRLF endings still has its pair found")
}
