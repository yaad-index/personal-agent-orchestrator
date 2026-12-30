package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

func TestATemplateCarriesNothingOfAnyOneAgent(t *testing.T) {
	for field, line := range map[string]string{
		"name": "name: a", "tags": "tags: [x]", "workdir": "workdir: /w", "user": "user: alice",
		"mode": "mode: auto",
	} {
		_, err := DecodeProfileFields([]byte("backend: claude-code\n" + line + "\n"))
		require.Error(t, err, field)
		assert.True(t, errors.Is(err, ErrLegacyProfile), field)
		assert.Contains(t, err.Error(), field, "names what it carries")
		assert.Contains(t, err.Error(), "ADR-0065")
	}
	_, err := DecodeProfileFields([]byte("backend: claude-code\naccount: sub\n"))
	assert.NoError(t, err, "a default account is the template's")
}

func TestATemplateIsNamedByItsFile(t *testing.T) {
	dir := t.TempDir()
	writeRaw(t, filepath.Join(dir, "Bad Name.yaml"), "backend: claude-code\n")
	set, err := Loader{}.LoadDefinitions(dir)
	require.NoError(t, err)
	err = set.Err()
	assert.ErrorContains(t, err, "lowercase letters")
}

func boolp(b bool) *bool { return &b }

func TestWorkspaceAccounts(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	const one = "11111111-1111-4111-8111-111111111111"
	const two = "22222222-2222-4222-8222-222222222222"
	o := Orchestrator{Accounts: []Account{{Name: "work", Metered: boolp(true), Reader: "codex-subscription", WorkspaceID: one}, {Name: "personal", Metered: boolp(false), WorkspaceID: two}}}
	o.Accounts[0].LoginOwner = "alice"
	require.NoError(t, (Loader{}).checkAccounts("pao.yaml", o.Accounts))
	require.Error(t, (Loader{Backends: backend.Table{}}).checkAccounts("pao.yaml", o.Accounts), "an empty table must not supply the compiled workspace meter")
	other := o.Accounts[1]
	other.LoginOwner = "bob"
	require.ErrorContains(t, (Loader{}).checkAccounts("pao.yaml", []Account{o.Accounts[0], other}), "only one login_owner")
	for _, a := range []Account{
		{Name: "bad", LoginOwner: "alice", Metered: boolp(false)},
		{Name: "bad", Metered: boolp(true), Reader: "codex-subscription"},
		{Name: "bad", Metered: boolp(true), Reader: "claude-subscription", WorkspaceID: one},
		{Name: "bad", WorkspaceID: "not-a-workspace", Metered: boolp(false)},
		{Name: "bad", WorkspaceID: one, Metered: boolp(true)},
		{Name: "bad", WorkspaceID: one, Metered: boolp(false), Login: &AccountLogin{}},
	} {
		require.ErrorContains(t, (Loader{}).checkAccounts("pao.yaml", []Account{a}), "workspace_id")
	}
	tmpl, err := DecodeProfileFields([]byte(`backend: codex
account: work
share_login: true
inherit: [instructions, mcp, skills, settings]
startup:
  command: codex -c forced_login_method=chatgpt
  ready_pattern: ready
  ready_timeout: 60s
transcript:
  format: codex
`))
	require.NoError(t, err)
	// held to its backend as loading the configuration holds a template
	tmpl.ProvisionedLogin = tmpl.ShareLogin
	require.NoError(t, CheckBackend(tmpl, o))
	assert.Equal(t, one, o.withWorkspace(tmpl).WorkspaceID, "an agent started from it works in its account's workspace")
	personal := tmpl
	personal.Account = "personal"
	assert.Equal(t, two, o.withWorkspace(personal).WorkspaceID)
	unshared := tmpl
	unshared.ProvisionedLogin = false
	require.ErrorContains(t, CheckBackend(unshared, o), "share_login", "a codex template asks for the shared login")
	tmpl.Startup.Command = "codex"
	require.ErrorContains(t, CheckBackend(tmpl, o), "a named ChatGPT account", "a workspace account is a ChatGPT login's")
	require.ErrorContains(t, CheckBackend(core.Profile{Backend: "claude-code", Account: "work"}, o), "workspace_id")
}

// Configured agents are withdrawn (ADR-0146): every agent starts from a
// profile. What configured one is refused at load with the reason, and nothing
// in it is read or converted.
func TestAgentsDirIsRefusedAtLoad(t *testing.T) {
	path := setup(t, map[string]string{"cc.yaml": ccTemplate})
	write(t, path, "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\nagents_dir: crew\n")
	_, err := Load(path)
	require.Error(t, err)
	assert.ErrorContains(t, err, path+": agents_dir is set")
	assert.ErrorContains(t, err, "agent files are withdrawn")
	assert.ErrorContains(t, err, "ADR-0146")

	// The setting is refused whenever it is present, whatever its value.
	for _, v := range []string{`""`, "", "~", "[]"} {
		write(t, path, "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\nagents_dir: "+v+"\n")
		_, err = Load(path)
		assert.ErrorContains(t, err, path+": agents_dir is set", "agents_dir: %s", v)
	}
}

func TestAnAgentFileBesideTheConfigIsRefusedAtLoad(t *testing.T) {
	path := setup(t, map[string]string{"cc.yaml": ccTemplate})
	testAgentFilesRefused(t, path)
}

// The directory beside the config is read as named, not as a pattern.
func TestAnAgentFileBesideAConfigInAPatternLikeDirectoryIsRefused(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "1038[prod]")
	path := filepath.Join(dir, "pao.yaml")
	write(t, path, "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n")
	write(t, filepath.Join(dir, "profiles", "cc.yaml"), ccTemplate)
	testAgentFilesRefused(t, path)
}

func TestAnUnreadableAgentsDirectoryIsAnError(t *testing.T) {
	path := setup(t, map[string]string{"cc.yaml": ccTemplate})
	// a file where the directory would be cannot be read as one
	write(t, filepath.Join(filepath.Dir(path), "agents"), "not a directory\n")
	_, err := Load(path)
	assert.ErrorContains(t, err, filepath.Join(filepath.Dir(path), "agents"), "an error reading the directory is not taken for an empty one")
}

func testAgentFilesRefused(t *testing.T, path string) {
	t.Helper()
	dir := filepath.Dir(path)
	notes := filepath.Join(dir, "agents", "notes.yaml")
	books := filepath.Join(dir, "agents", "books.yaml")
	write(t, notes, "name: notes\nprofile: cc\nuser: alice\ntags: [alice]\n")
	write(t, books, "name: books\nprofile: cc\nuser: alice\ntags: [alice]\n")
	_, err := Load(path)
	require.Error(t, err)
	assert.ErrorContains(t, err, "agent files are withdrawn")
	assert.ErrorContains(t, err, "every agent is started from a profile")
	assert.ErrorContains(t, err, "ADR-0146")
	assert.ErrorContains(t, err, "remove "+books+", "+notes, "names each file")

	require.NoError(t, os.Remove(notes))
	require.NoError(t, os.Remove(books))
	write(t, filepath.Join(dir, "agents", "README.md"), "notes\n")
	_, err = Load(path)
	assert.NoError(t, err, "only an agent file is refused; an empty agents directory is not one")
}

func TestAutoRestartPerAgentIsRefusedAtLoad(t *testing.T) {
	path := setup(t, map[string]string{"cc.yaml": ccTemplate})
	base := "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n"
	for _, agents := range []string{" \n    notes: false", " {}", " null", "", " []"} {
		write(t, path, base+"auto_restart:\n  enabled: true\n  agents:"+agents+"\n")
		_, err := Load(path)
		require.Error(t, err, "agents:%s is refused whenever the key is present", agents)
		assert.ErrorContains(t, err, "auto_restart.agents is withdrawn")
		assert.ErrorContains(t, err, "auto_restart.profiles")
		assert.ErrorContains(t, err, "ADR-0146")
	}

	write(t, path, base+"auto_restart:\n  enabled: true\n  profiles:\n    cc: false\n")
	cfg, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, AutoRestart{Enabled: true, Profiles: map[string]bool{"cc": false}}, cfg.Orchestrator.AutoRestart)
}

// Automatic resume is switched per profile, the node's setting applying to
// every profile that is not named (ADR-0142, ADR-0146).
func TestAutoRestartIsSwitchedByProfile(t *testing.T) {
	assert.False(t, AutoRestart{}.Allows("cc"), "off unless enabled")
	on := AutoRestart{Enabled: true, Profiles: map[string]bool{"quiet": false}}
	assert.True(t, on.Allows("cc"), "a profile not named takes the node's setting")
	assert.False(t, on.Allows("quiet"), "a profile switched off")
	off := AutoRestart{Profiles: map[string]bool{"cc": true}}
	assert.True(t, off.Allows("cc"), "a profile switched on where the node's is off")
	assert.False(t, off.Allows("other"))
}

func TestTheNodeMayNameItsOwner(t *testing.T) {
	path := setup(t, map[string]string{"cc.yaml": ccTemplate})
	write(t, path, "node: n1\nowner: alice\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n")
	cfg, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, "alice", cfg.Orchestrator.Owner, "the person the operator acts for")

	write(t, path, "node: n1\nowner: Not A Name\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n")
	_, err = Load(path)
	assert.ErrorContains(t, err, `owner "Not A Name" must name a person`)
}

// No agent is listed in configuration, so no agent's tool grant converts to a
// tag it carries: each is refused with its fix.
func TestEveryAgentsToolGrantIsRefusedByTheConferral(t *testing.T) {
	st := t.TempDir()
	write(t, filepath.Join(st, "grants.json"), `{"version": 1, "grants": [`+
		`{"subject": "agent:notes", "kind": "tool", "tag": "lights"},`+
		`{"subject": "agent:notes", "kind": "tool", "name": "ha__TurnOn"},`+
		`{"subject": "person:alice", "kind": "tool", "tag": "lights"},`+
		`{"subject": "agent:notes", "kind": "agent", "name": "books"}]}`)
	c, err := PlanConferral(&Config{Orchestrator: Orchestrator{StateDir: st}})
	require.NoError(t, err)
	assert.Empty(t, c.Convert)
	assert.Empty(t, c.Drop)
	require.Len(t, c.Refused, 2, "an agent's tool grants alone")
	assert.Contains(t, c.Refused[0], "agent:notes reaches tag lights")
	assert.Contains(t, c.Refused[0], "pao access revoke agent:notes --tool-tag lights")
	assert.Contains(t, c.Refused[1], "agent:notes reaches the tool ha__TurnOn by name")
	assert.False(t, c.Clean())

	c, err = PlanConferral(&Config{Orchestrator: Orchestrator{StateDir: t.TempDir()}})
	require.NoError(t, err)
	assert.True(t, c.Clean(), "no grants, nothing to convert")
}

// A backend may reserve a command spelling before substitution even though
// the expanded command is legal. The old launch path saw only the latter.
type rawCommandOwner struct{ backend.Adapter }

func (rawCommandOwner) Owned(command string) []string {
	if command == "run {model}" {
		return []string{"{model}"}
	}
	return nil
}

func TestProfileFilesHaveOneVerdict(t *testing.T) {
	dir := t.TempDir()
	o := Orchestrator{ProfilesDir: dir}
	ld := Loader{Backends: Loader{}.Drivers()}
	ld.Backends["example"] = rawCommandOwner{ld.Backends["claude-code"]}
	raw := "backend: example\nstartup: {command: 'run {model}', ready_timeout: 5s}\ntranscript: {format: claude-code}\n"
	expanded := ccTemplate + "launch_tools: ['bad,name']\n"
	writeRaw(t, filepath.Join(dir, "raw.yaml"), raw)
	writeRaw(t, filepath.Join(dir, "expanded.yaml"), expanded)
	writeRaw(t, filepath.Join(dir, "valid.yaml"), ccTemplate+"tools: [Read]\nworkdir: {files: {hello: world}}\n")
	standalone, err := ld.LoadDefinitions(dir)
	require.NoError(t, err)
	_, ok := standalone.Get("raw")
	require.True(t, ok)
	p, err := ld.DecodeProfileFields([]byte(expanded))
	require.NoError(t, err)
	require.NoError(t, ld.CheckBackend(p, o))
	set, err := ld.LoadProfiles(o)
	require.NoError(t, err)
	require.Equal(t, []string{"valid"}, set.Names())
	require.Len(t, set.Failed(), 2)
	assert.ErrorContains(t, set.Err(), "remove")
	assert.ErrorContains(t, set.Err(), "bad,name")
}
