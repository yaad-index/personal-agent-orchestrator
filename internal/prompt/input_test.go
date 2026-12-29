package prompt

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// glyphs are the input glyphs of the two harnesses whose panes these tests
// draw; each adapter declares its own.
var glyphs = []string{"❯", "›"}

func TestAtInputRecognizesTheIdlePromptWhateverTheBannerSays(t *testing.T) {
	for name, pane := range map[string]string{
		"claude idle, bare":            "──────\n❯\u00a0\n──────\n  ⏵⏵ bypass permissions on (shift+tab to cycle)\n",
		"claude idle, placeholder":     "──────\n❯ Try \"refactor <filepath>\"\n──────\n  ⏵⏵ auto mode on\n",
		"claude idle, reworded footer": "──────\n❯\u00a0\n──────\n  esc to interrupt · ctrl+t for tasks\n",
		"claude idle, reworded hint":   "──────\n❯ Ask me anything\n──────\n  press ? for the cheat sheet\n",
		"codex idle":                   "  Welcome banner, any words\n\n› Ask Codex to do something\n\n  ? for shortcuts\n",
		"codex idle, reworded":         "  A different banner\n\n› Describe a task\n\n  ctrl+k for help\n",
		"boxed older ui":               "╭────╮\n│ >  │\n╰────╯\n",
	} {
		t.Run(name, func(t *testing.T) { assert.True(t, AtInput(pane, glyphs)) })
	}
}

func TestAtInputIsNotAMenuOrAQuote(t *testing.T) {
	for name, pane := range map[string]string{
		"empty":            "",
		"banner only":      "Welcome to Harness 9\nLoading...\n",
		"claude trust":     "Trust this folder?\n\n ❯ No, exit\n   Yes, I trust this folder\n\n enter to confirm\n",
		"codex numbered":   "› 1. Review hooks\n  2. Trust all and continue\n",
		"menu cursor last": "Choose a colour\n\n  red\n❯ blue\n  green\n",
		"two cursors":      "Continue?\n❯ yes\n❯ no\n",
		"bare under text":  "Continue?\n❯ \n",
		"ruled menu":       "Continue?\n──────\n❯ Yes\n  No\n",
		"boxed menu":       "╭─────────╮\n│ › Yes   │\n│   No    │\n╰─────────╯\n",
		"marked menu":      "Continue?\n──────\n❯ ● Yes\n  ○ No\n",
		"marked, padded":   "Continue?\n──────\n❯ ● Yes\n    No\n",
		"quoted shell":     "$ echo hi\n> not a prompt\n",
		"input then more":  "❯ old\nline1\nline2\nline3\nline4\nline5\nline6\nline7\n",
	} {
		t.Run(name, func(t *testing.T) { assert.False(t, AtInput(pane, glyphs)) })
	}
}

func TestAtInputReadsOnlyTheGlyphsItIsGiven(t *testing.T) {
	codex := "  Welcome banner, any words\n\n› Ask Codex to do something\n\n  ? for shortcuts\n"
	claude := "──────\n❯\u00a0\n──────\n  ⏵⏵ bypass permissions on (shift+tab to cycle)\n"
	assert.True(t, AtInput(codex, []string{"›"}))
	assert.False(t, AtInput(codex, []string{"❯"}), "another harness's glyph is no input line")
	assert.True(t, AtInput(claude, []string{"❯"}))
	assert.False(t, AtInput(claude, nil), "no glyphs, no input line")
	assert.True(t, AtInput("╭────╮\n│ >  │\n╰────╯\n", nil), "a boxed > needs no declared glyph")
}
