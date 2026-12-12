package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"

	"github.com/yaad-index/personal-agent-orchestrator/internal/grants"
)

const ccTmpl = "backend: claude-code\nstartup:\n  command: run\n  ready_pattern: R\n  ready_timeout: 5s\ntranscript:\n  format: claude-code\n"

// conferralNode is a converted-layout node with an HA upstream, the bundle ha
// carrying its tool, agents boss and bee, and the given grants.
func conferralNode(t *testing.T, grantsJSON, extraConf string, agents map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "pao.yaml")
	writeRaw(t, path, "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n"+upstreamsConf+
		"tags:\n  ha:\n    tools: [ha__TurnOn]\n"+extraConf)
	writeRaw(t, filepath.Join(dir, "profiles", "cc.yaml"), ccTmpl)
	for name, body := range agents {
		writeRaw(t, filepath.Join(dir, "agents", name+".yaml"), body)
	}
	if grantsJSON != "" {
		writeRaw(t, filepath.Join(dir, "state", "grants.json"), grantsJSON)
	}
	return path
}

func TestAToolTagGrantBecomesTheTagOnItsAgent(t *testing.T) {
	path := conferralNode(t, `{"version":3,"grants":[{"subject":"agent:boss","kind":"tool","tag":"ha"},{"subject":"operator","kind":"agent","tag":"team"}]}`, "",
		map[string]string{"boss": "# boss\nname: boss\nprofile: cc\ntags: [team]\ntranscript:\n  path: /t/b\n", "bee": "name: bee\nprofile: cc\ntranscript:\n  path: /t/e\n"})
	dir := filepath.Dir(path)

	done, err := Migrate(path)
	require.NoError(t, err)
	require.Len(t, done, 1)
	assert.Equal(t, []string{"ha"}, done[0].Tags)
	b, err := os.ReadFile(filepath.Join(dir, "agents", "boss.yaml"))
	require.NoError(t, err)
	assert.Equal(t, "# boss\nname: boss\nprofile: cc\ntags: [team, ha]\ntranscript:\n  path: /t/b\nuser: op\n", string(b), "the tag added, the rest kept")

	store, err := grants.Open(filepath.Join(dir, "state", "grants.json"))
	require.NoError(t, err)
	assert.Equal(t, []grants.Entry{{Subject: "operator", Kind: "agent", Tag: "team"}}, store.Document().Grants, "the agent's tool grant is gone, a person's kept")
	_, err = os.Stat(filepath.Join(dir, "state", "grants.json.pre-0065"))
	require.NoError(t, err)
	_, err = os.Stat(filepath.Join(dir, "state", ConferralMarker))
	require.NoError(t, err, "marked converted")

	cfg, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, []string{"team", "ha"}, cfg.Profiles[1].Tags, "boss now carries what its grant gave it")
	again, err := Migrate(path)
	require.NoError(t, err)
	assert.Empty(t, again)
}

func TestATagAnAgentAlreadyCarriedAndHeldAGrantForIsNoCollision(t *testing.T) {
	path := conferralNode(t, `{"version":1,"grants":[{"subject":"agent:boss","kind":"tool","tag":"ha"}]}`, "",
		map[string]string{"boss": "name: boss\nprofile: cc\ntags: [ha]\ntranscript:\n  path: /t/b\n"})
	done, err := Migrate(path)
	require.NoError(t, err)
	assert.Empty(t, done, "nothing to add")
	store, err := grants.Open(filepath.Join(filepath.Dir(path), "state", "grants.json"))
	require.NoError(t, err)
	assert.Empty(t, store.Document().Grants, "the grant the tag now stands for is removed")
}

func TestAConversionThatWouldConferUnseenIsRefusedUntilConfirmed(t *testing.T) {
	path := conferralNode(t, "", "", map[string]string{"boss": "name: boss\nprofile: cc\ntags: [ha]\ntranscript:\n  path: /t/b\n"})
	dir := filepath.Dir(path)
	writeRaw(t, filepath.Join(dir, "state", "recipes", "fake.yaml"), "name: fake\ntags: [ha, temp]\nprofile:\n  backend: x\n")

	_, err := Migrate(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "boss:ha: carrying the tag would now give the tools of its bundle")
	assert.Contains(t, err.Error(), "fake:ha", "a recipe's tag too")
	assert.NotContains(t, err.Error(), "temp", "a tag that carries nothing confers nothing")
	_, statErr := os.Stat(filepath.Join(dir, "state", ConferralMarker))
	assert.True(t, os.IsNotExist(statErr))

	_, err = Migrate(path, "boss:ha")
	require.Error(t, err, "one confirmed, one left")
	assert.NotContains(t, err.Error(), "boss:ha:")
	_, err = Migrate(path, "boss:ha", "nobody:ha")
	assert.ErrorContains(t, err, "--confer nobody:ha: no agent or recipe carries that tag as a collision")

	_, err = Migrate(path, "boss:ha", "fake:ha")
	require.NoError(t, err)
	_, statErr = os.Stat(filepath.Join(dir, "state", ConferralMarker))
	require.NoError(t, statErr, "converted once every collision is confirmed")
}

func TestGrantsThatCannotBecomeTagsAreListedAndRefused(t *testing.T) {
	path := conferralNode(t, `{"version":1,"grants":[{"subject":"agent:boss","kind":"tool","name":"ha__TurnOn"},{"subject":"agent:tmp-x","kind":"tool","tag":"ha"}]}`, "",
		map[string]string{"boss": "name: boss\nprofile: cc\ntranscript:\n  path: /t/b\n"})
	_, err := Migrate(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "agent:boss reaches the tool ha__TurnOn by name")
	assert.Contains(t, err.Error(), "agent:tmp-x reaches tag ha, and no agent file here is tmp-x")
	b, err := os.ReadFile(filepath.Join(filepath.Dir(path), "agents", "boss.yaml"))
	require.NoError(t, err)
	assert.NotContains(t, string(b), "tags", "nothing changed")
}

func TestATagWithAnExecBlockConfersTheExecTool(t *testing.T) {
	conf := "secrets:\n  - {name: k, file: /dev/null}\nhosts:\n  deploy@web1: {key: k, known_hosts: \"web1 ssh-ed25519 AAAA\"}\n"
	path := conferralNode(t, "", "  lab:\n    exec: {hosts: [deploy@web1]}\n"+conf, map[string]string{"boss": "name: boss\nprofile: cc\ntags: [lab]\ntranscript:\n  path: /t/b\n"})
	_, err := Migrate(path)
	assert.ErrorContains(t, err, "boss:lab", "a tag with an exec block carries the exec tool, so carrying it is a collision too")
}

func TestTheGovernorsProposeGrantIsKeptAndATaglessAgentGetsTags(t *testing.T) {
	path := conferralNode(t, `{"version":1,"grants":[{"subject":"agent:gov","kind":"tool","name":"propose_command"},{"subject":"agent:boss","kind":"tool","tag":"ha"}]}`, "",
		map[string]string{"gov": "name: gov\nprofile: cc\ntranscript:\n  path: /t/g\n", "boss": "name: boss\nprofile: cc\ntranscript:\n  path: /t/b\n"})
	dir := filepath.Dir(path)
	_, err := Migrate(path)
	require.NoError(t, err, "the propose grant is no conversion to refuse")
	b, err := os.ReadFile(filepath.Join(dir, "agents", "boss.yaml"))
	require.NoError(t, err)
	assert.Equal(t, "name: boss\nprofile: cc\ntags: [ha]\ntranscript:\n  path: /t/b\nuser: op\n", string(b), "tags placed after name and profile")
	store, err := grants.Open(filepath.Join(dir, "state", "grants.json"))
	require.NoError(t, err)
	assert.Equal(t, []grants.Entry{{Subject: "agent:gov", Kind: "tool", Name: "propose_command"}}, store.Document().Grants)
}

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
