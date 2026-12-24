package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend/builtin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

const legacyProfile = `# notes: hand-written
name: notes
tags: [home, writing]
backend: claude-code
workdir: /srv/agents/notes
# who it belongs to
user: alice
account: sub
inherit: [instructions]
log_channel: notes-log
message_prefix: name
levels:
  tool_call: 2
budget:
  floor: 10
startup:
  command: claude --model sonnet
  ready_pattern: READY
  ready_timeout: 30s
transcript:
  format: claude-code
  path: /home/u/.claude/projects/-srv-agents-notes
`

func TestATemplateCarriesNothingOfAnyOneAgent(t *testing.T) {
	for field, line := range map[string]string{
		"name": "name: a", "tags": "tags: [x]", "workdir": "workdir: /w", "user": "user: alice",
		"transcript.path": "transcript:\n  format: claude-code\n  path: /p", "log_channel": "log_channel: l",
		"message_prefix": "message_prefix: name", "levels": "levels:\n  tool_call: 1", "budget": "budget:\n  floor: 5",
		"mode": "mode: auto",
	} {
		_, err := ParseTemplate([]byte("backend: claude-code\n" + line + "\n"))
		require.Error(t, err, field)
		assert.True(t, errors.Is(err, ErrLegacyProfile), field)
		assert.Contains(t, err.Error(), field, "names what it carries")
		assert.Contains(t, err.Error(), "pao config migrate")
	}
	_, err := ParseTemplate([]byte("backend: claude-code\naccount: sub\n"))
	assert.NoError(t, err, "a default account is the template's")
}

func TestAnAgentNamesItsTemplateAndItsOwnSettingsWin(t *testing.T) {
	_, err := ParseInstance([]byte("name: a\n"))
	assert.ErrorContains(t, err, "profile is required")
	_, err = ParseInstance([]byte("name: a\nprofile: cc\nbackend: x\n"))
	assert.Error(t, err, "how to run a backend is not the agent's to say")

	in, err := ParseInstance([]byte("name: a\nprofile: cc\ntags: [t]\nworkdir: /w\nuser: alice\ntranscript:\n  path: /p\n"))
	require.NoError(t, err)
	tmpl := core.Profile{Backend: "claude-code", Account: "sub", Startup: core.Startup{Command: "run"}, Transcript: core.Transcript{Format: "claude-code"}}
	p := in.Resolve(tmpl)
	assert.Equal(t, core.Profile{Name: "a", Tags: []string{"t"}, Workdir: "/w", User: "alice", Backend: "claude-code", Account: "sub",
		Startup: core.Startup{Command: "run"}, Transcript: core.Transcript{Format: "claude-code", Path: "/p"}}, p)
	in.Account = "other"
	assert.Equal(t, "other", in.Resolve(tmpl).Account, "an agent may draw on another account than its template's")
}

func TestATemplateIsNamedByItsFile(t *testing.T) {
	dir := t.TempDir()
	writeRaw(t, filepath.Join(dir, "Bad Name.yaml"), "backend: claude-code\n")
	_, err := LoadTemplates(dir)
	assert.ErrorContains(t, err, "named by its file")
	_, err = ParseAgent([]byte("name: a\nprofile: absent\n"), Templates{}, Orchestrator{})
	assert.ErrorContains(t, err, `profile "absent" is no template`)
}

func TestSplittingAnOldProfileLosesNothing(t *testing.T) {
	name, tmpl, agent, err := SplitLegacy([]byte(legacyProfile))
	require.NoError(t, err)
	assert.Equal(t, "notes", name)
	assert.Contains(t, string(agent), "# notes: hand-written", "the file's head comment rides on name, the agent's")
	assert.Contains(t, string(agent), "# who it belongs to\nuser: alice", "comments go with their settings")
	assert.Contains(t, string(agent), "name: notes\nprofile: notes\n", "the template is named right after the agent")
	assert.NotContains(t, string(tmpl), "#")

	old, err := ParseProfile([]byte(legacyProfile), Orchestrator{Accounts: []Account{{Name: "sub", Metered: boolp(false)}}})
	require.NoError(t, err)
	tp, err := ParseTemplate(tmpl)
	require.NoError(t, err, string(tmpl))
	in, err := ParseInstance(agent)
	require.NoError(t, err, string(agent))
	assert.Equal(t, old, in.Resolve(tp), "the agent over its template is the old profile exactly")

	_, _, _, err = SplitLegacy([]byte("backend: x\n"))
	assert.Error(t, err, "no name to split by")
}

// loadableLegacy is legacyProfile without a log channel, which would need the
// node's channels configured.
var loadableLegacy = strings.Replace(legacyProfile, "log_channel: notes-log\n", "", 1)

func TestMigrateConvertsOnceKeepsTheOriginalAndNeverOverwrites(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pao.yaml")
	writeRaw(t, path, "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\naccounts:\n  - {name: sub, metered: false}\n")
	writeRaw(t, filepath.Join(dir, "profiles", "old-file.yaml"), loadableLegacy)
	writeRaw(t, filepath.Join(dir, "profiles", "cc.yaml"), "backend: claude-code\n")

	_, err := Load(path)
	require.ErrorIs(t, err, ErrLegacyProfile, "a node never reads an old profile as a template")

	done, err := Migrate(path)
	require.NoError(t, err)
	require.Len(t, done, 1, "the template already written as one is left alone")
	assert.Equal(t, filepath.Join(dir, "profiles", "notes.yaml"), done[0].Template, "the template is named after the agent")
	assert.Equal(t, filepath.Join(dir, "agents", "notes.yaml"), done[0].Agent)
	_, err = os.Stat(filepath.Join(dir, "profiles", "old-file.yaml"))
	assert.True(t, os.IsNotExist(err), "the old file is replaced by the template")
	kept, err := os.ReadFile(filepath.Join(dir, "profiles", "old-file.yaml.pre-0065"))
	require.NoError(t, err)
	assert.Equal(t, loadableLegacy, string(kept))

	cfg, err := Load(path)
	require.NoError(t, err)
	require.Len(t, cfg.Profiles, 1)
	assert.Equal(t, "notes", cfg.Profiles[0].Name)

	again, err := Migrate(path)
	require.NoError(t, err)
	assert.Empty(t, again, "nothing left to do")

	writeRaw(t, filepath.Join(dir, "profiles", "dup.yaml"), loadableLegacy)
	_, err = Migrate(path)
	assert.ErrorContains(t, err, "agent file", "an agent file is never overwritten")
	require.NoError(t, os.Remove(filepath.Join(dir, "profiles", "dup.yaml")))

	writeRaw(t, filepath.Join(dir, "profiles", "other.yaml"), strings.Replace(loadableLegacy, "name: notes", "name: cc", 1))
	_, err = Migrate(path)
	assert.ErrorContains(t, err, "template file", "a template is never overwritten")
	b, err := os.ReadFile(filepath.Join(dir, "profiles", "cc.yaml"))
	require.NoError(t, err)
	assert.Equal(t, "backend: claude-code\n", string(b))
	_, err = os.Stat(filepath.Join(dir, "agents", "cc.yaml"))
	assert.True(t, os.IsNotExist(err), "and nothing of that profile was written")
}

func TestSeveralAgentsRunOnOneTemplate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pao.yaml")
	writeRaw(t, path, "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n")
	writeRaw(t, filepath.Join(dir, "profiles", "cc.yaml"), "backend: claude-code\nstartup:\n  command: run\n  ready_pattern: R\n  ready_timeout: 5s\ntranscript:\n  format: claude-code\n")
	for _, n := range []string{"a", "b"} {
		writeRaw(t, filepath.Join(dir, "agents", n+".yaml"), "name: "+n+"\nprofile: cc\ntags: ["+n+"]\ntranscript:\n  path: /t/"+n+"\n")
	}
	cfg, err := Load(path)
	require.NoError(t, err)
	require.Len(t, cfg.Profiles, 2)
	assert.Equal(t, []string{"a"}, cfg.Profiles[0].Tags)
	assert.Equal(t, "/t/b", cfg.Profiles[1].Transcript.Path)
	assert.Equal(t, filepath.Join(dir, "agents"), cfg.Orchestrator.AgentsDir)

	empty := t.TempDir()
	writeRaw(t, filepath.Join(empty, "pao.yaml"), "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n")
	cfg, err = Load(filepath.Join(empty, "pao.yaml"))
	require.NoError(t, err, "no agents directory is a node with no agents")
	assert.Empty(t, cfg.Profiles)
}

func boolp(b bool) *bool { return &b }

func TestAnAgentsOwnerTagIsItsUser(t *testing.T) {
	human := func(n string) bool { return n == "alice" || n == "bob" }
	check := func(user string, tags ...string) error {
		return CheckOwnerTag(core.Profile{Name: "a", User: user, Tags: tags}, human)
	}
	assert.NoError(t, check("alice", "alice", "main", "team"))
	assert.NoError(t, check("", "team"), "no user:, no owner tag: a shared agent")
	assert.NoError(t, check("carol", "carol"), "user:'s own tag, though no subject of that name is on this node yet")
	assert.ErrorContains(t, check("alice", "alice", "bob"), "2 owner tags")
	assert.ErrorContains(t, check("", "bob"), `owner tag "bob" but has no user:`)
	assert.ErrorContains(t, check("alice", "team"), "no owner tag")
	assert.ErrorContains(t, check("alice", "bob"), `owner tag "bob" but has user: alice`)
}

func TestEveryAgentFileNamesItsUserAndTheNodeMayNameItsOwner(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pao.yaml")
	writeRaw(t, path, "node: n1\nowner: alice\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n")
	writeRaw(t, filepath.Join(dir, "profiles", "cc.yaml"), "backend: claude-code\nstartup:\n  command: run\n  ready_pattern: R\n  ready_timeout: 5s\ntranscript:\n  format: claude-code\n")
	agent := filepath.Join(dir, "agents", "a.yaml")
	// written as it is, without the user writeRaw gives every other test's
	require.NoError(t, os.MkdirAll(filepath.Dir(agent), 0o755))
	require.NoError(t, os.WriteFile(agent, []byte("name: a\nprofile: cc\ntags: [a]\ntranscript:\n  path: /t/a\n"), 0o600))
	_, err := Load(path)
	require.Error(t, err)
	assert.ErrorContains(t, err, agent+": user is required: every agent belongs to a person", "refused at load, naming the file (ADR-0078)")

	require.NoError(t, os.WriteFile(agent, []byte("name: a\nprofile: cc\nuser: alice\ntags: [a, alice]\ntranscript:\n  path: /t/a\n"), 0o600))
	cfg, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, "alice", cfg.Profiles[0].User)
	assert.Equal(t, "alice", cfg.Orchestrator.Owner, "the person the operator acts for")

	writeRaw(t, path, "node: n1\nowner: Not A Name\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n")
	_, err = Load(path)
	assert.ErrorContains(t, err, `owner "Not A Name" must name a person`)
}

func TestAnAgentsModeIsItsOwn(t *testing.T) {
	in, err := ParseInstance([]byte("name: a\nprofile: cc\nmode: plan\n"))
	require.NoError(t, err)
	assert.Equal(t, core.ModePlan, in.Resolve(core.Profile{}).Mode)

	templates := Templates{"cc": {Backend: "claude-code", Startup: core.Startup{Command: "run"}, Transcript: core.Transcript{Format: "claude-code"}}}
	_, err = ParseAgent([]byte("name: a\nprofile: cc\nuser: alice\ntags: [alice]\nmode: yolo\ntranscript:\n  path: /p\n"), templates, Orchestrator{})
	assert.ErrorContains(t, err, `mode "yolo" is not one of`)
}

// TestAnAgentThatRunsUnconfinedAndInheritsSettingsButNotSkillsIsRefused pins
// ADR-0117 point 3 at the configuration check: an agent whose mode, with its
// tags', is not auto or skip runs unconfined, where nothing keeps the user's
// skills out once it inherits the user's settings. In auto or skip mode it is
// confined, and the hidden folders do.
func TestAnAgentThatRunsUnconfinedAndInheritsSettingsButNotSkillsIsRefused(t *testing.T) {
	template := func(inherit string) core.Profile {
		p, err := ParseTemplate([]byte(compactable + "inherit: " + inherit + "\n"))
		require.NoError(t, err)
		return p
	}
	templates := Templates{"cc": template("[settings]"), "both": template("[settings, skills]"), "none": template("[]")}
	o := Orchestrator{Tags: map[string]Bundle{"loose": {Mode: core.ModeAuto}}}
	agent := func(profile, extra string) error {
		_, err := ParseAgent([]byte("name: a\nprofile: "+profile+"\nuser: alice\ntranscript:\n  path: /p\n"+extra), templates, o)
		return err
	}
	err := agent("cc", "tags: [alice]\nunconfined: true\n")
	require.Error(t, err)
	assert.ErrorContains(t, err, "it is set unconfined")
	assert.ErrorContains(t, err, "cannot shut out skills")
	assert.ErrorContains(t, agent("cc", "tags: [alice, loose]\nunconfined: true\n"), "cannot shut out skills", "whatever its mode")
	for _, mode := range []string{"", "mode: plan\n", "mode: auto\n", "mode: skip\n"} {
		assert.NoError(t, agent("cc", "tags: [alice]\n"+mode), "sandboxed, whatever its mode: %q", mode)
	}
	assert.NoError(t, agent("both", "tags: [alice]\nunconfined: true\n"))
	assert.NoError(t, agent("none", "tags: [alice]\nunconfined: true\n"))
}

func TestUnconfinedIsAnAgentsOwnNeverATemplates(t *testing.T) {
	_, err := ParseTemplate([]byte(compactable + "unconfined: true\n"))
	require.ErrorIs(t, err, ErrLegacyProfile)
	assert.ErrorContains(t, err, "unconfined")

	in, err := ParseInstance([]byte("name: a\nprofile: cc\nunconfined: true\n"))
	require.NoError(t, err)
	assert.True(t, in.Resolve(core.Profile{}).Unconfined, "set by the agent's file")
	in, err = ParseInstance([]byte("name: a\nprofile: cc\n"))
	require.NoError(t, err)
	assert.False(t, in.Resolve(core.Profile{Unconfined: true}).Unconfined, "never carried over from a template")
}

func TestWorkspaceAccounts(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	const one = "11111111-1111-4111-8111-111111111111"
	const two = "22222222-2222-4222-8222-222222222222"
	o := Orchestrator{Accounts: []Account{{Name: "work", Metered: boolp(true), Reader: "codex-subscription", WorkspaceID: one}, {Name: "personal", Metered: boolp(false), WorkspaceID: two}}}
	o.Accounts[0].LoginOwner = "alice"
	require.NoError(t, checkAccounts("pao.yaml", o.Accounts))
	other := o.Accounts[1]
	other.LoginOwner = "bob"
	require.ErrorContains(t, checkAccounts("pao.yaml", []Account{o.Accounts[0], other}), "only one login_owner")
	for _, a := range []Account{
		{Name: "bad", LoginOwner: "alice", Metered: boolp(false)},
		{Name: "bad", Metered: boolp(true), Reader: "codex-subscription"},
		{Name: "bad", Metered: boolp(true), Reader: "claude-subscription", WorkspaceID: one},
		{Name: "bad", WorkspaceID: "not-a-workspace", Metered: boolp(false)},
		{Name: "bad", WorkspaceID: one, Metered: boolp(true)},
		{Name: "bad", WorkspaceID: one, Metered: boolp(false), Login: &AccountLogin{}},
	} {
		require.ErrorContains(t, checkAccounts("pao.yaml", []Account{a}), "workspace_id")
	}
	tmpl, err := ParseTemplate([]byte(`backend: codex
account: work
inherit: [instructions, mcp, skills, settings]
startup:
  command: codex -c forced_login_method=chatgpt
  ready_pattern: ready
  ready_timeout: 60s
transcript:
  format: codex
`))
	require.NoError(t, err)
	require.NoError(t, CheckBackend(tmpl, o))
	for _, tc := range []struct{ name, override, want string }{
		{"alpha", "", one}, {"beta", "account: personal\n", two},
	} {
		wd := filepath.Join(home, tc.name)
		dir := builtin.Table().TranscriptDirs()[tmpl.Backend](home, core.Profile{Name: tc.name, Workdir: wd})
		body := tc.override + "name: " + tc.name + "\nprofile: chat\nuser: alice\ntags: [alice]\nworkdir: " + wd + "\ntranscript:\n  path: " + dir + "\n"
		p, err := ParseAgent([]byte(body), Templates{"chat": tmpl}, o)
		require.NoError(t, err)
		require.Equal(t, tc.want, p.WorkspaceID)
		require.Empty(t, p.LoginOwner)
		service := filepath.Join(home, ".codex")
		rw, _ := builtin.Table().HomeBinds(p, home)
		require.NotContains(t, rw, service)

		optIn := body + "share_login: true\n"
		shared, err := ParseAgent([]byte(optIn), Templates{"chat": tmpl}, o)
		if tc.override != "" {
			require.ErrorContains(t, err, "login_owner")
			continue
		}
		require.NoError(t, err)
		require.Equal(t, p.Account, shared.Account)
		require.Equal(t, p.WorkspaceID, shared.WorkspaceID)
		require.Equal(t, "alice", shared.LoginOwner)
		rw, _ = builtin.Table().HomeBinds(shared, home)
		require.Contains(t, rw, service)
		_, err = ParseAgent([]byte(strings.ReplaceAll(optIn, "alice", "bob")), Templates{"chat": tmpl}, o)
		require.ErrorContains(t, err, "login_owner")
	}
	tmpl.Startup.Command = "codex"
	require.ErrorContains(t, CheckBackend(tmpl, o), "workspace_id")
	require.ErrorContains(t, CheckBackend(core.Profile{Backend: "claude-code", Account: "work"}, o), "workspace_id")
}
