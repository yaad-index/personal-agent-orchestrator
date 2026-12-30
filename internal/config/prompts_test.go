package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

const themePrompt = "prompts:\n  - about: choose the theme\n    match: Choose the text style that looks best\n    keys: [Enter]\n    tries: 2\n"

func TestATemplateCarriesTheBackendsStartUpPrompts(t *testing.T) {
	p, err := DecodeProfileFields([]byte("backend: claude-code\n" + themePrompt))
	require.NoError(t, err)
	assert.Equal(t, []core.StartPrompt{{About: "choose the theme", Match: "Choose the text style that looks best", Keys: []string{"Enter"}, Tries: 2}}, p.Prompts)
	_, err = DecodeProfileFields([]byte("backend: x\nprompts:\n  - about: pick\n    match: 'Pick one'\n    keys: [Down, Down, '2', Enter]\n"))
	assert.NoError(t, err, "named keys, a digit")
}

func TestATemplateSaysHowItsBackendsMenusLook(t *testing.T) {
	p, err := DecodeProfileFields([]byte("backend: claude-code\nblocking: '(?m)^\\s*❯ '\n"))
	require.NoError(t, err)
	assert.Equal(t, `(?m)^\s*❯ `, p.Blocking)
	_, err = DecodeProfileFields([]byte("backend: x\nblocking: '('\n"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "blocking:")
}

func TestATemplatesPromptIsRefused(t *testing.T) {
	for name, c := range map[string]struct{ prompt, want string }{
		"no about":     {"  - match: x\n    keys: [Enter]\n", "about"},
		"no match":     {"  - about: a\n    keys: [Enter]\n", "match is required"},
		"bad match":    {"  - about: a\n    match: '('\n    keys: [Enter]\n", "match:"},
		"no keys":      {"  - about: a\n    match: x\n", "1 to 10 keys"},
		"a line typed": {"  - about: a\n    match: x\n    keys: ['rm -rf ~']\n", `key "rm -rf ~" is not a key`},
		"two letters":  {"  - about: a\n    match: x\n    keys: [yes]\n", `key "yes" is not a key`},
		"control key":  {"  - about: a\n    match: x\n    keys: [C-c]\n", `key "C-c" is not a key`},
		"too many":     {"  - about: a\n    match: x\n    keys: [Down, Down, Down, Down, Down, Down, Down, Down, Down, Down, Enter]\n", "1 to 10 keys"},
		"tries":        {"  - about: a\n    match: x\n    keys: [Enter]\n    tries: 11\n", "tries must be 0 to 10"},
	} {
		_, err := DecodeProfileFields([]byte("backend: x\nprompts:\n" + c.prompt))
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), c.want, name)
	}
}
