package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
)

const olderGroups = `node: n1
profiles_dir: profiles
state_dir: state
token_env: PAO_TOKEN
gate:
  groups:
    # the operator's own
    git-push:
      level: red
      commands: [git]
    power: {level: red, commands: [reboot, halt]}
    builds: {level: yellow, commands: [make]}
    privilege: {}
` + upstreamsConf + `tags:
  ha:
    tools: [ha__TurnOn, ha__TurnOff, ha__Status]
    policy:
      - {tool: ha__TurnOff, match: fridge, effect: deny}
      - {tool: ha__Status, effect: deny}
      - {tool: ha__TurnOn, effect: ask}
  lights:
    tools: [ha__TurnOn]
`

func TestMigratingTurnsATagsRulesIntoRedGroupsAndDescribesEveryRedGroup(t *testing.T) {
	path, err := channelsConfig(t, "")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, []byte(olderGroups), 0o600))
	_, err = Load(path)
	require.ErrorContains(t, err, "pao config migrate", "the older config is refused at load until it is migrated")

	done, err := migrateGroups(path)
	require.NoError(t, err)
	require.Equal(t, []Migration{{Config: path, Kept: path + ".pre-0114", Groups: true}}, done)
	kept, err := os.ReadFile(path + ".pre-0114")
	require.NoError(t, err)
	assert.Equal(t, olderGroups, string(kept), "the original is kept as it was")

	cfg, err := Load(path)
	require.NoError(t, err, "the migrated config loads")
	ha := cfg.Orchestrator.Tags["ha"]
	assert.Empty(t, ha.Policy)
	assert.Equal(t, map[string]DangerGroup{
		"denied": {Level: "red", Description: deniedText, Tools: []string{"ha__Status"}, Matches: []ToolMatch{{Tool: "ha__TurnOff", Match: "fridge"}}},
		"asked":  {Level: "red", Description: askedText, Tools: []string{"ha__TurnOn"}},
	}, ha.Groups, "a deny and an ask both red: an ask still asks in every mode")
	assert.Empty(t, cfg.Orchestrator.Tags["lights"].Groups)

	node := cfg.Orchestrator.Gate.Groups
	assert.Equal(t, seededText("git-push"), node["git-push"].Description, "the operator's own red group")
	var shipped string
	for _, g := range gate.ShippedGroups() {
		if g.Name == "power" {
			shipped = g.Description
		}
	}
	assert.Equal(t, shipped, node["power"].Description, "a red group with a shipped group's name has its text")
	assert.Empty(t, node["builds"].Description, "a yellow group needs none")
	assert.Empty(t, node["privilege"].Description, "nor an emptied one")

	b, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(b), "# the operator's own", "comments are kept")

	again, err := migrateGroups(path)
	require.NoError(t, err)
	assert.Empty(t, again, "nothing left to convert")
}

func TestMigratingRefusesToMergeRulesIntoAGroupOfTheSameName(t *testing.T) {
	_, _, err := ConvertGroups([]byte(upstreamsConf + `tags:
  ha:
    tools: [ha__TurnOff]
    groups:
      denied: {level: yellow, tools: [ha__TurnOff]}
    policy:
      - {tool: ha__TurnOff, effect: deny}
`))
	assert.ErrorContains(t, err, "tags.ha: groups.denied is already defined")
}

func TestARedGroupWithNoDescriptionIsRefusedAtLoad(t *testing.T) {
	for name, body := range map[string]string{
		"node": "gate:\n  groups:\n    git-push: {level: red, commands: [git]}\n",
		"tag":  upstreamsConf + "tags:\n  ha:\n    tools: [ha__TurnOff]\n    groups:\n      off: {level: red, tools: [ha__TurnOff]}\n",
	} {
		_, err := channelsConfig(t, body)
		assert.ErrorIs(t, err, ErrUndescribedRed, name)
	}
	for name, body := range map[string]string{
		"emptied": "gate:\n  groups:\n    privilege: {level: red}\n",
		"yellow":  "gate:\n  groups:\n    builds: {level: yellow, commands: [make]}\n",
	} {
		_, err := channelsConfig(t, body)
		assert.NoError(t, err, name)
	}
}

func TestTheMigrationRunsBeforeTheConferralWhichLoadsTheConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pao.yaml")
	write(t, path, olderGroups)
	write(t, filepath.Join(dir, "profiles", "a.yaml"), "name: a\nbackend: claude-code\n"+startup)
	_, err := Migrate(path)
	require.NoError(t, err)
	_, err = Load(path)
	assert.NoError(t, err)
}
