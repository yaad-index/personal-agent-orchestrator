package claudecode

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/prompt"
)

func TestClaudeCodesIdleInputLineIsReadByItsOwnGlyph(t *testing.T) {
	glyphs := backend.Table{Name: Adapter{}}.InputGlyphs(core.Profile{Backend: Name})
	assert.Equal(t, []string{"❯"}, glyphs)
	for name, pane := range map[string]string{
		"bare":        "──────\n❯\u00a0\n──────\n  ⏵⏵ bypass permissions on (shift+tab to cycle)\n",
		"placeholder": "──────\n❯ Try \"refactor <filepath>\"\n──────\n  ⏵⏵ auto mode on\n",
	} {
		assert.True(t, prompt.AtInput(pane, glyphs), name)
	}
	assert.False(t, prompt.AtInput("Trust this folder?\n\n ❯ No, exit\n   Yes, I trust this folder\n", glyphs), "a menu is no input line")
}

func TestAStoredTranscriptInTheUsersOwnProjectsIsShared(t *testing.T) {
	home := filepath.Join(string(filepath.Separator), "home", "u")
	projects := filepath.Join(home, ".claude", "projects")
	for path, shared := range map[string]bool{
		projects:                            true,
		filepath.Join(projects, "-srv-wd"):  true,
		filepath.Join(projects, "..", "x"):  false,
		filepath.Join(home, ".claude"):      false,
		filepath.Join(home, ".claude", "p"): false,
		projects + "-other":                 false,
	} {
		assert.Equal(t, shared, Adapter{}.SharedTranscript(home, path), path)
	}
}
