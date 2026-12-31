package config

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// adminSettings are the SettingKeys whose change is a node-admin change. With
// rootSettings they must name every SettingKey, so a new key of pao.yaml is
// placed in a tier on purpose.
var adminSettings = []string{
	"auto_restart", "budget", "inbox_days", "inbox_max_mb", "level", "message_prefix",
	"message_window", "notice_per_minute", "notice_quiet_hours", "notify_label", "outbound_files", "priorities", "tasks", "temp", "ui_upload_max_mb",
}

func TestEverySettingIsPlacedInATierAndTheOperatorsKeysAreLeftOut(t *testing.T) {
	for _, k := range SettingKeys {
		_, root := rootSettings[k]
		assert.True(t, root != slices.Contains(adminSettings, k), "%s is in exactly one tier", k)
	}
	for k := range rootSettings {
		assert.Contains(t, SettingKeys, k)
	}
	for _, k := range append(slices.Clone(OperatorKeys), KeyAccounts, KeyGate, KeyMCPUpstreams, KeySecrets, KeyTags) {
		assert.NotContains(t, SettingKeys, k)
	}
	for _, k := range OperatorKeys {
		assert.NotContains(t, RewrittenKeys, k)
	}
	assert.Contains(t, RewrittenKeys, "budget")
	assert.True(t, slices.IsSorted(RewrittenKeys))
}

func TestANodeSettingIsSetWholeAndTieredByWhatItHolds(t *testing.T) {
	pao, _ := folderNode(t, nil)
	write(t, pao, "# mine\n"+paoHead+providerPool+"listen: 127.0.0.1:7744 # keep\n")
	s := NewStore(pao, Loader{}, nil)

	p, err := s.Propose(EditNodeSetting(Set, "budget", "poll: 7m\n"))
	require.NoError(t, err)
	require.NotNil(t, p)
	tier, why := p.Tier()
	assert.Equal(t, NodeAdmin, tier)
	assert.Empty(t, why)
	assert.Equal(t, []string{"budget"}, p.PaoKeys())
	_, err = s.Apply(p)
	require.NoError(t, err)
	cfg := mustLoad(t, pao)
	assert.Equal(t, "7m0s", cfg.Orchestrator.Budget.Poll.String())
	body := read(t, pao)
	assert.Contains(t, body, "# keep", "every other key keeps its comment")
	assert.Contains(t, body, "# mine")
	assert.Equal(t, 1, strings.Count(body, paoMarker))

	p, err = s.Propose(EditNodeSetting(Set, "budget", "poll: 7m\n"))
	require.NoError(t, err)
	assert.Nil(t, p, "a setting already so is no change")

	p, err = s.Propose(EditNodeSetting(Set, "unattended_tags", "[ops]"))
	require.NoError(t, err)
	tier, why = p.Tier()
	assert.Equal(t, NodeRoot, tier)
	assert.Equal(t, []string{"it changes which tasks run without the gate asking"}, why)

	p, err = s.Propose(EditNodeSetting(Remove, "budget", ""))
	require.NoError(t, err)
	_, err = s.Apply(p)
	require.NoError(t, err)
	assert.NotContains(t, read(t, pao), "budget:")

	for key, want := range map[string]string{
		"hosts":         "the operator's alone",
		"listen":        "the operator's alone",
		"mcp_bindable":  "the operator's alone",
		"tags":          "has its own tools",
		"secrets":       "has its own tools",
		"no_such_thing": "no setting",
	} {
		_, err := s.Propose(EditNodeSetting(Set, key, "{}"))
		assert.ErrorContains(t, err, want, key)
	}
	_, err = s.Propose(EditNodeSetting(Set, "budget", "poll: [not a duration]"))
	assert.Error(t, err, "a value that does not load is refused")
	_, err = s.Propose(EditNodeSetting(Set, "budget", "a: 1\n---\nb: 2\n"))
	assert.ErrorContains(t, err, "one YAML document")
	_, err = s.Propose(EditNodeSetting(Remove, "budget", "poll: 1m"))
	assert.ErrorContains(t, err, "remove takes no value")
}

func TestTheGatesGroupsAndSettingsAreEditedOneByOne(t *testing.T) {
	pao, _ := folderNode(t, nil)
	s := NewStore(pao, Loader{}, nil)
	group := "level: red\ndescription: Ships a build.\ncommands: [deploy]\n"

	_, err := s.Propose(EditDangerGroup(Remove, "deploys", ""))
	require.ErrorContains(t, err, "does not exist")
	p, err := s.Propose(EditDangerGroup(Set, "deploys", group))
	require.NoError(t, err)
	tier, why := p.Tier()
	assert.Equal(t, NodeRoot, tier)
	assert.Contains(t, why, "it changes the gate's settings")
	_, err = s.Apply(p)
	require.NoError(t, err)
	assert.Equal(t, "red", mustLoad(t, pao).Orchestrator.Gate.Groups["deploys"].Level)

	p, err = s.Propose(EditDangerGroup(Set, "deploys", "level: yellow\ncommands: [deploy]\n"))
	require.NoError(t, err)
	_, err = s.Apply(p)
	require.NoError(t, err)
	assert.Equal(t, "yellow", mustLoad(t, pao).Orchestrator.Gate.Groups["deploys"].Level, "set replaces a group there")

	_, err = s.Propose(EditDangerGroup(Set, "deploys", "level: red\nwhat: x\n"))
	assert.Error(t, err, "an unknown field is refused")
	_, err = s.Propose(EditDangerGroup(Set, "a/b", group))
	assert.Error(t, err)

	p, err = s.Propose(EditGateSetting(Set, "ask_timeout", "5m"))
	require.NoError(t, err)
	_, err = s.Apply(p)
	require.NoError(t, err)
	cfg := mustLoad(t, pao)
	assert.Equal(t, "5m0s", cfg.Orchestrator.Gate.AskTimeout.String())
	assert.Contains(t, cfg.Orchestrator.Gate.Groups, "deploys", "a setting keeps the groups")

	_, err = s.Propose(EditGateSetting(Set, "groups", "{}"))
	assert.ErrorContains(t, err, "set_danger_group")
	p, err = s.Propose(EditGateSetting(Remove, "ask_timeout", ""))
	require.NoError(t, err)
	_, err = s.Apply(p)
	require.NoError(t, err)
	p, err = s.Propose(EditDangerGroup(Remove, "deploys", ""))
	require.NoError(t, err)
	_, err = s.Apply(p)
	require.NoError(t, err)
	assert.Empty(t, mustLoad(t, pao).Orchestrator.Gate.Groups)
}
