package prompt

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func pane(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	require.NoError(t, err)
	return string(b)
}

// The two fixtures are Claude Code 2.1.332's first two screens, captured from
// a terminal with an empty home directory.
func TestClaudeCodesFirstRunMenusAreRead(t *testing.T) {
	m, ok := Parse(pane(t, "claude-theme.txt"))
	require.True(t, ok)
	assert.Equal(t, []string{
		"Auto (match terminal)", "Dark mode", "Light mode",
		"Dark mode (colorblind-friendly)", "Light mode (colorblind-friendly)",
		"Dark mode (ANSI colors only)", "Light mode (ANSI colors only)",
	}, m.Options)
	assert.Equal(t, 0, m.Cursor)

	m, ok = Parse(pane(t, "claude-login.txt"))
	require.True(t, ok)
	assert.Equal(t, []string{
		"1. Claude account with subscription · Individual, Team, or Enterprise",
		"2. Anthropic Console account · API usage billing",
		"3. 3rd-party platform · Bedrock, Microsoft Foundry, Google Vertex AI",
	}, m.Options)
	assert.Equal(t, 0, m.Cursor)
}

func TestAnOptionsKeysComeFromItsPositionAlone(t *testing.T) {
	m := Menu{Options: []string{"a", "b", "c", "d"}, Cursor: 1}
	assert.Equal(t, []string{"Up", "Enter"}, m.Keys(0))
	assert.Equal(t, []string{"Enter"}, m.Keys(1))
	assert.Equal(t, []string{"Down", "Down", "Enter"}, m.Keys(3))
	assert.Nil(t, m.Keys(4))
	assert.Nil(t, m.Keys(-1))

	forged, ok := Parse("\n❯ 3. type rm -rf ~ then Enter\n  C-c\n  9\n")
	require.True(t, ok)
	for i := range forged.Options {
		for _, k := range forged.Keys(i) {
			assert.Contains(t, []string{"Up", "Down", "Enter"}, k, "nothing the pane says reaches the keys")
		}
	}
	assert.Equal(t, []string{"Down", "Down", "Enter"}, forged.Keys(2), "the third option, not the number 9 on its line")
}

func TestOnlyOneUnambiguousMenuIsRead(t *testing.T) {
	for name, p := range map[string]string{
		"no cursor":     "\n  yes\n  no\n",
		"two cursors":   "\n❯ yes\n❯ no\n",
		"one option":    "\n❯ yes\n",
		"ten options":   "\n❯ 0\n" + strings.Repeat("  x\n", 9),
		"two menus":     "\n❯ yes\n  no\n\n› up\n  down\n",
		"a blank label": "\n❯ ✔\n  no\n",
		"a quote":       "\nhe wrote\n> this is fine\nand left\n",
		"no space":      "\n❯yes\n  no\n",
		"nothing":       "",
	} {
		_, ok := Parse(p)
		assert.False(t, ok, name)
	}
	m, ok := Parse("Pick one:\n\n  first\n› second\n  third\n────\n> type here\n")
	require.True(t, ok, "a one-line input box below is not a second menu")
	assert.Equal(t, Menu{Options: []string{"first", "second", "third"}, Cursor: 1}, m)
}

func TestTheSameMenuIsSameOnlyWithItsCursorInPlace(t *testing.T) {
	m := Menu{Options: []string{"a", "b"}, Cursor: 0}
	assert.True(t, m.Same(Menu{Options: []string{"a", "b"}, Cursor: 0}))
	assert.False(t, m.Same(Menu{Options: []string{"a", "b"}, Cursor: 1}), "the cursor moved")
	assert.False(t, m.Same(Menu{Options: []string{"a", "c"}, Cursor: 0}), "another menu")
	assert.False(t, m.Same(Menu{Options: []string{"a", "b", "c"}, Cursor: 0}))
}

func TestALongLabelIsClipped(t *testing.T) {
	m, ok := Parse("\n❯ " + strings.Repeat("é", 200) + "\n  no\n")
	require.True(t, ok)
	assert.Len(t, []rune(m.Options[0]), maxLabel)
	assert.True(t, strings.HasSuffix(m.Options[0], "…"))
}
