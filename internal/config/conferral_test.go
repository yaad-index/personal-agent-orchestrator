package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

func TestSetAgentModeKeepsTheRestOfTheFile(t *testing.T) {
	in := "# the reports agent\nname: notes\nprofile: cc\nmode: plan # for now\ntags: [team]\n"
	out, err := SetAgentMode([]byte(in), core.ModeAuto)
	require.NoError(t, err)
	assert.Contains(t, string(out), "# the reports agent")
	a, err := ParseInstance(out)
	require.NoError(t, err)
	assert.Equal(t, core.ModeAuto, a.Mode)
	assert.Equal(t, []string{"team"}, a.Tags)

	out, err = SetAgentMode([]byte("name: notes\nprofile: cc\n"), core.ModePlan)
	require.NoError(t, err)
	a, err = ParseInstance(out)
	require.NoError(t, err)
	assert.Equal(t, core.ModePlan, a.Mode, "a file with no mode gets one")

	for _, m := range []core.Mode{"", "yolo"} {
		_, err = SetAgentMode([]byte(in), m)
		assert.Error(t, err, m)
	}
}

func TestChangeAgentTagsKeepsTheRestOfTheFile(t *testing.T) {
	in := "# the reports agent\nname: notes\nprofile: cc\ntags: [team, old] # its tags\ntranscript:\n  path: /t # where\n"
	out, err := ChangeAgentTags([]byte(in), []string{"night", "team"}, []string{"old"})
	require.NoError(t, err)
	got := string(out)
	assert.Contains(t, got, "# the reports agent")
	assert.Contains(t, got, "# where")
	a, err := ParseInstance(out)
	require.NoError(t, err)
	assert.Equal(t, []string{"team", "night"}, a.Tags, "old removed, night added, team not twice")
	assert.Equal(t, "/t", a.Transcript.Path)

	out, err = ChangeAgentTags([]byte("name: notes\nprofile: cc\n"), []string{"night"}, nil)
	require.NoError(t, err)
	a, err = ParseInstance(out)
	require.NoError(t, err)
	assert.Equal(t, []string{"night"}, a.Tags, "a file with no tags gets them")
}
