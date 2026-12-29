package codex

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/prompt"
)

func TestCodexsIdleInputLineIsReadByItsOwnGlyph(t *testing.T) {
	glyphs := backend.Table{Name: Adapter{}}.InputGlyphs(core.Profile{Backend: Name})
	assert.Equal(t, []string{"›"}, glyphs)
	for name, pane := range map[string]string{
		"idle":     "  Welcome banner, any words\n\n› Ask Codex to do something\n\n  ? for shortcuts\n",
		"reworded": "  A different banner\n\n› Describe a task\n\n  ctrl+k for help\n",
	} {
		assert.True(t, prompt.AtInput(pane, glyphs), name)
	}
	assert.False(t, prompt.AtInput("› 1. Review hooks\n  2. Trust all and continue\n", glyphs), "a numbered menu is no input line")
}

func TestCodexKeepsNoSharedTranscriptPlace(t *testing.T) {
	_, ok := backend.Adapter(Adapter{}).(backend.SharedTranscripter)
	assert.False(t, ok, "a stored codex transcript path is checked by the adapter, never moved")
}
