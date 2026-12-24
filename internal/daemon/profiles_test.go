package daemon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend/builtin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend/claudecode"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// profileText is an agent's file, on the template cc.
func profileText(name, extra string) string {
	return "# hand-written, kept as it is\nname: " + name + "\nprofile: cc\nuser: alice\ntags: [home, alice]\n" +
		"transcript:\n  path: /tmp/t\n" + extra
}

const ccTemplate = "backend: claude-code\ninherit: [instructions, skills, settings, memory]\n" +
	"startup:\n  command: run\n  ready_pattern: READY\n  ready_timeout: 5s\n" +
	"transcript:\n  format: claude-code\n"

func profileSetup(t *testing.T) (*profileFiles, *registry.Registry, string) {
	t.Helper()
	dir := t.TempDir()
	templates := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(templates, "cc.yaml"), []byte(ccTemplate), 0o600))
	reg := registry.New()
	return compiledBackends().newProfileFiles(dir, templates, config.Orchestrator{Owner: "alice"}, reg, compiledBackends().checkProfile), reg, dir
}

func TestANewProfileIsWrittenAsGivenAndBecomesAnAgentAtOnce(t *testing.T) {
	f, reg, dir := profileSetup(t)
	text := profileText("notes", "")
	got, err := f.Create(text)
	require.NoError(t, err)
	assert.Equal(t, local.ProfileJSON{File: "notes.yaml", Name: "notes", Template: "cc", Backend: "claude-code", Tags: []string{"home", "alice"}, Status: local.ProfileLoaded}, got)

	b, err := os.ReadFile(filepath.Join(dir, "notes.yaml"))
	require.NoError(t, err)
	assert.Equal(t, text, string(b), "the text as written, comment and all")
	p, state, ok := reg.Lookup("notes")
	require.True(t, ok, "the node knows the agent without a restart")
	assert.Equal(t, core.Stopped, state)
	assert.Equal(t, []string{"home", "alice"}, p.Tags)

	_, err = f.Create(text)
	assert.ErrorIs(t, err, local.ErrExists, "a second profile of the same name")
}

func TestAnInvalidProfileIsRefusedAndNothingIsWritten(t *testing.T) {
	f, reg, dir := profileSetup(t)
	for _, text := range []string{"name: x\n", "not: [yaml", profileText("x", "unknown_key: 1\n"), profileText("Bad Name", "")} {
		_, err := f.Create(text)
		assert.ErrorIs(t, err, local.ErrInvalid, text)
	}
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Empty(t, entries)
	assert.Empty(t, reg.All())
}

func TestAStoppedAgentTakesItsSavedProfileAtOnce(t *testing.T) {
	f, reg, _ := profileSetup(t)
	_, err := f.Create(profileText("notes", ""))
	require.NoError(t, err)
	got, err := f.Save("notes.yaml", strings.Replace(profileText("notes", ""), "tags: [home, alice]", "tags: [home, alice, writing]", 1))
	require.NoError(t, err)
	assert.Equal(t, local.ProfileLoaded, got.Status)
	p, _, _ := reg.Lookup("notes")
	assert.Equal(t, []string{"home", "alice", "writing"}, p.Tags)
}

func TestARunningAgentKeepsItsProfileUntilItStops(t *testing.T) {
	f, reg, _ := profileSetup(t)
	_, err := f.Create(profileText("notes", ""))
	require.NoError(t, err)
	require.NoError(t, reg.SetState("notes", core.Running))

	got, err := f.Save("notes.yaml", strings.Replace(profileText("notes", ""), "tags: [home, alice]", "tags: [writing, alice]", 1))
	require.NoError(t, err)
	assert.Equal(t, local.ProfileRestart, got.Status)
	assert.True(t, got.Running)
	p, _, _ := reg.Lookup("notes")
	assert.Equal(t, []string{"home", "alice"}, p.Tags, "the running agent's profile is untouched")

	list, err := f.List()
	require.NoError(t, err)
	assert.Equal(t, local.ProfileRestart, list[0].Status)

	next, ok := f.takePending("notes")
	require.True(t, ok)
	assert.Equal(t, []string{"writing", "alice"}, next.Tags)
	_, ok = f.takePending("notes")
	assert.False(t, ok, "handed over once")
}

func TestAProfileKeepsItsAgentsName(t *testing.T) {
	f, _, _ := profileSetup(t)
	_, err := f.Create(profileText("notes", ""))
	require.NoError(t, err)
	_, err = f.Save("notes.yaml", profileText("other", ""))
	assert.ErrorIs(t, err, local.ErrInvalid)
	assert.Contains(t, err.Error(), "a new name is a new profile")
}

func TestOnlyAPlainProfileFileCanBeAddressed(t *testing.T) {
	f, _, dir := profileSetup(t)
	require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(dir), "outside.yaml"), []byte(profileText("o", "")), 0o644))
	for _, file := range []string{"../outside.yaml", "notes", ".hidden.yaml", "a/b.yaml", "missing.yaml"} {
		_, err := f.Get(file)
		assert.ErrorIs(t, err, local.ErrNotFound, file)
		_, err = f.Save(file, profileText("notes", ""))
		assert.ErrorIs(t, err, local.ErrNotFound, file)
	}
}

func TestTheListSaysWhatTheNodeRunsOfEachFile(t *testing.T) {
	f, reg, dir := profileSetup(t)
	_, err := f.Create(profileText("loaded", ""))
	require.NoError(t, err)
	// written by hand after the node started
	require.NoError(t, os.WriteFile(filepath.Join(dir, "handmade.yaml"), []byte(profileText("handmade", "")), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "broken.yaml"), []byte("name: [oops"), 0o644))
	_ = reg

	list, err := f.List()
	require.NoError(t, err)
	require.Len(t, list, 3)
	by := map[string]local.ProfileJSON{}
	for _, p := range list {
		by[p.File] = p
	}
	assert.Equal(t, local.ProfileLoaded, by["loaded.yaml"].Status)
	assert.Equal(t, local.ProfileNotApplied, by["handmade.yaml"].Status, "a file the node has not taken")
	assert.Equal(t, local.ProfileInvalid, by["broken.yaml"].Status)
	assert.NotEmpty(t, by["broken.yaml"].Error)
	assert.Empty(t, by["broken.yaml"].Name)

	got, err := f.Get("handmade.yaml")
	require.NoError(t, err)
	assert.Equal(t, profileText("handmade", ""), got.Text)
	_, err = f.Save("handmade.yaml", got.Text)
	require.NoError(t, err)
	_, _, ok := reg.Lookup("handmade")
	assert.True(t, ok, "saving a hand-made file applies it")

	_, err = f.Save("broken.yaml", profileText("loaded", ""))
	assert.ErrorIs(t, err, local.ErrExists, "a fixed file cannot take another file's agent")
	_, err = f.Save("broken.yaml", profileText("fixed", ""))
	require.NoError(t, err, "an invalid file can be fixed")
}

func TestAProfileTheNodeCannotRunIsRefused(t *testing.T) {
	f, _, _ := profileSetup(t)
	require.NoError(t, os.WriteFile(filepath.Join(f.templates, "nope.yaml"), []byte(strings.Replace(ccTemplate, "format: claude-code", "format: nope", 1)), 0o600))
	_, err := f.Create(strings.Replace(profileText("x", ""), "profile: cc", "profile: nope", 1))
	assert.ErrorIs(t, err, local.ErrInvalid, "a transcript format the node cannot read")
	_, err = f.Create(strings.Replace(profileText("y", ""), "profile: cc", "profile: absent", 1))
	assert.ErrorIs(t, err, local.ErrInvalid, "a template the node does not have")
}

func TestATemporaryAgentsNameIsTaken(t *testing.T) {
	f, reg, _ := profileSetup(t)
	require.NoError(t, reg.AddTemp(core.Profile{Name: "tmp-a"}, registry.TempInfo{}))
	_, err := f.Create(profileText("tmp-a", ""))
	assert.ErrorIs(t, err, local.ErrExists)
}

func TestAProfileCreatedOnTheNodeRunsAndAnEditAppliesAtItsRestart(t *testing.T) {
	var templates string
	n := startNodeWith(t, map[string]string{"a": ""}, func(dir, script string, cfg *config.Config) {
		cfg.Orchestrator.ProfilesDir = filepath.Join(dir, "profiles")
		cfg.Orchestrator.AgentsDir = filepath.Join(dir, "agents")
		templates = cfg.Orchestrator.ProfilesDir
		require.NoError(t, os.MkdirAll(cfg.Orchestrator.ProfilesDir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(templates, "echo.yaml"), []byte("backend: claude-code\n"+
			"startup:\n  command: \"env TRANSCRIPT="+filepath.Join(dir, "transcripts", "b.jsonl")+" sh "+script+"\"\n"+
			"  ready_pattern: READY>\n  ready_timeout: 700ms\ntranscript:\n  format: claude-code\n"), 0o600))
	})
	ctx := context.Background()
	text := "name: b\nprofile: echo\nuser: alice\ntags: [team, alice]\nworkdir: " + n.dir + "\n" +
		"transcript:\n  path: " + filepath.Join(n.dir, "transcripts", "b.jsonl") + "\n"
	created, err := n.client.CreateProfile(ctx, text)
	require.NoError(t, err)
	assert.Equal(t, local.ProfileLoaded, created.Status)
	assert.Equal(t, "echo", created.Template)
	tmpls, err := n.client.Templates(ctx)
	require.NoError(t, err)
	assert.Equal(t, []local.TemplateJSON{{Name: "echo", Backend: "claude-code", Drafts: true}}, tmpls, "served at /v1/templates")
	echo, err := n.client.Template(ctx, "echo")
	require.NoError(t, err)
	assert.Contains(t, echo.Text, "ready_pattern: READY>")

	_, err = n.client.Post(ctx, "human", "hi", "name", "b")
	require.NoError(t, err, "the new agent is addressable without restarting pao")
	assert.Equal(t, "echo: [human]: hi", n.next(t).Text)

	saved, err := n.client.SaveProfile(ctx, "b.yaml", strings.Replace(text, "tags: [team, alice]", "tags: [team, alice, later]", 1))
	require.NoError(t, err)
	assert.Equal(t, local.ProfileRestart, saved.Status)
	require.NoError(t, n.client.AgentAction(ctx, "b", "restart"))
	list, err := n.client.Profiles(ctx)
	require.NoError(t, err)
	for _, p := range list {
		if p.Name == "b" {
			assert.Equal(t, local.ProfileLoaded, p.Status, "the restart applied it")
			assert.Equal(t, []string{"team", "alice", "later"}, p.Tags)
		}
	}
}

func TestADraftIsAProfileTheNodeWouldLoadAndNothingIsWritten(t *testing.T) {
	f, reg, dir := profileSetup(t)
	text, err := f.Draft(local.ProfileDraftJSON{Name: "notes", Workdir: "/srv/agents/notes", Tags: []string{"home", "writing"}})
	require.NoError(t, err)
	templates, err := config.LoadTemplates(f.templates)
	require.NoError(t, err)
	p, err := config.ParseAgent([]byte(text), templates, config.Orchestrator{})
	require.NoError(t, err, text)
	assert.Equal(t, "notes", p.Name)
	assert.Equal(t, []string{"home", "writing", "alice"}, p.Tags)
	assert.Equal(t, "/srv/agents/notes", p.Workdir)
	assert.Equal(t, "run", p.Startup.Command, "the template's, the node's only Claude Code one")
	home, _ := os.UserHomeDir()
	assert.Equal(t, filepath.Join(claudecode.ConfigDir(home, core.Profile{Name: "notes", Workdir: "/srv/agents/notes"}), "projects", "-srv-agents-notes"), p.Transcript.Path, "where Claude Code keeps that directory's transcripts, in the agent's own home")
	assert.Contains(t, text, "# notes: an agent run on template cc.")
	entries, _ := os.ReadDir(dir)
	assert.Empty(t, entries)
	assert.Empty(t, reg.All())

	for name, d := range map[string]local.ProfileDraftJSON{
		"bad name":     {Name: "Notes", Workdir: "/srv/x"},
		"relative dir": {Name: "n", Workdir: "srv/x"},
		"unclean dir":  {Name: "n", Workdir: "/srv/../x"},
		"a model":      {Name: "n", Workdir: "/srv/x", Model: "sonnet"},
		"no template":  {Name: "n", Workdir: "/srv/x", Profile: "absent"},
		"bad tag":      {Name: "n", Workdir: "/srv/x", Tags: []string{"Has Space"}},
	} {
		_, err := f.Draft(d)
		assert.ErrorIs(t, err, local.ErrInvalid, name)
	}
}

func TestCreateNeverOverwritesAFile(t *testing.T) {
	f, _, dir := profileSetup(t)
	// notes.yaml holds another agent, written by hand
	require.NoError(t, os.WriteFile(filepath.Join(dir, "notes.yaml"), []byte(profileText("other", "")), 0o644))
	_, err := f.Create(profileText("notes", ""))
	assert.ErrorIs(t, err, local.ErrExists)
	b, err := os.ReadFile(filepath.Join(dir, "notes.yaml"))
	require.NoError(t, err)
	assert.Contains(t, string(b), "name: other", "the file is as it was")
}

func TestAConfiguredAgentIsOneOfTheProfilesNeverATemporaryOne(t *testing.T) {
	f, reg, _ := profileSetup(t)
	configured := configuredIn(reg)
	_, err := f.Create(profileText("notes", ""))
	require.NoError(t, err)
	require.NoError(t, reg.AddTemp(core.Profile{Name: "tmp-a"}, registry.TempInfo{}))
	assert.True(t, configured("notes"), "a profile added after start")
	assert.False(t, configured("tmp-a"))
	assert.False(t, configured("nobody"))
}

func TestADraftNamesItsTemplateWhereTheNodeHasSeveral(t *testing.T) {
	f, _, _ := profileSetup(t)
	require.NoError(t, os.WriteFile(filepath.Join(f.templates, "cc-opus.yaml"), []byte(strings.Replace(ccTemplate, "command: run", "command: run-opus", 1)), 0o600))
	_, err := f.Draft(local.ProfileDraftJSON{Name: "n", Workdir: "/srv/x"})
	assert.ErrorIs(t, err, local.ErrInvalid, "several templates a draft can be made on: which one is not guessed")
	text, err := f.Draft(local.ProfileDraftJSON{Name: "n", Workdir: "/srv/x", Profile: "cc-opus"})
	require.NoError(t, err)
	assert.Contains(t, text, "profile: cc-opus")
}

func TestADraftIsRefusedWithoutATemplateItCanBeMadeOn(t *testing.T) {
	f, _, _ := profileSetup(t)
	require.NoError(t, os.WriteFile(filepath.Join(f.templates, "other.yaml"), []byte(strings.Replace(ccTemplate, "backend: claude-code", "backend: elsewhere", 1)), 0o600))
	_, err := f.Draft(local.ProfileDraftJSON{Name: "n", Workdir: "/srv/x", Profile: "other"})
	assert.ErrorIs(t, err, local.ErrInvalid)
	assert.ErrorContains(t, err, "runs elsewhere, which the node cannot make an agent file for", "no adapter for the backend can tell where its transcripts go")
	tmpls, err := f.Templates()
	require.NoError(t, err)
	assert.Contains(t, tmpls, local.TemplateJSON{Name: "other", Backend: "elsewhere"}, "and it is not offered for a draft")

	require.NoError(t, os.Remove(filepath.Join(f.templates, "cc.yaml")))
	_, err = f.Draft(local.ProfileDraftJSON{Name: "n", Workdir: "/srv/x"})
	assert.ErrorContains(t, err, "no template in its profiles directory that it can make an agent from", "the other backend's template is not picked instead")
}

func TestTemplatesAreListedEachOnItsOwnAndReadNotWritten(t *testing.T) {
	f, _, _ := profileSetup(t)
	require.NoError(t, os.WriteFile(filepath.Join(f.templates, "old.yaml"), []byte("name: old\n"+ccTemplate), 0o600))
	got, err := f.Templates()
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, local.TemplateJSON{Name: "cc", Backend: "claude-code", Drafts: true}, got[0], "its backend's adapter can tell where a new agent's transcripts go")
	assert.Equal(t, "old", got[1].Name)
	assert.Contains(t, got[1].Error, "ADR-0065", "an old profile is shown with why, not hiding the others")

	one, err := f.Template("cc")
	require.NoError(t, err)
	assert.Equal(t, ccTemplate, one.Text)
	assert.Equal(t, "claude-code", one.Backend)
	for _, bad := range []string{"absent", "../cc", ".hidden", "a/b"} {
		_, err := f.Template(bad)
		assert.ErrorIs(t, err, local.ErrNotFound, bad)
	}
}

func TestCodexAndClaudeTemplatesOnOneNode(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f, reg, _ := profileSetup(t)
	template := `backend: codex
inherit: [instructions, mcp, skills, settings]
startup:
  command: codex --model gpt-5.4
  ready_pattern: 'for shortcuts'
  ready_timeout: 120s
transcript:
  format: codex
`
	require.NoError(t, os.WriteFile(filepath.Join(f.templates, "cx.yaml"), []byte(template), 0600))
	for _, name := range []string{"cx", "cc"} {
		text, err := f.Draft(local.ProfileDraftJSON{Name: "notes-" + name, Profile: name, Workdir: t.TempDir()})
		require.NoError(t, err)
		_, err = f.Create(text)
		require.NoError(t, err)
	}
	p, _, ok := reg.Lookup("notes-cx")
	require.True(t, ok)
	require.Equal(t, "codex", p.Backend)
	require.Equal(t, "codex", p.Transcript.Format)
	require.Contains(t, p.Transcript.Path, ".pao.codex")
	p.Transcript.Path = t.TempDir()
	require.ErrorContains(t, config.ValidateProfile(p), "transcript.path")
}

func TestDraftOffersServiceLoginOnlyToItsOwner(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	templates := t.TempDir()
	const template = `backend: codex
account: work
inherit: [instructions, mcp, skills, settings]
startup:
  command: codex -c forced_login_method=chatgpt
  ready_pattern: ready
  ready_timeout: 60s
transcript:
  format: codex
`
	require.NoError(t, os.WriteFile(filepath.Join(templates, "chat.yaml"), []byte(template), 0600))
	for _, owner := range []string{"", "bob", "alice"} {
		o := config.Orchestrator{Owner: "alice", StateDir: t.TempDir(), Accounts: []config.Account{{Name: "work", WorkspaceID: "11111111-1111-4111-8111-111111111111", LoginOwner: owner}}}
		reg := registry.New()
		f := compiledBackends().newProfileFiles(t.TempDir(), templates, o, reg, compiledBackends().checkProfile)
		text, err := f.Draft(local.ProfileDraftJSON{Name: "notes", Profile: "chat"})
		require.NoError(t, err)
		p, err := f.parse([]byte(text))
		require.NoError(t, err)
		require.Empty(t, p.LoginOwner)
		if owner != "alice" {
			require.NotContains(t, text, "share_login")
			continue
		}
		require.Contains(t, text, "history")
		require.Contains(t, text, "# share_login: true")
		_, err = f.Create(strings.Replace(text, "# share_login: true", "share_login: true", 1))
		require.NoError(t, err)
		saved, _, ok := reg.Lookup("notes")
		require.True(t, ok)
		require.Equal(t, owner, saved.LoginOwner)
		require.True(t, saved.AssignedHome)
	}
}

func TestCodexDraftDeliversTagSkills(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	o := config.Orchestrator{Owner: "alice", Skills: skillDir(t, "review", "other"), Tags: map[string]config.Bundle{"books": {Skills: []string{"review"}}}}
	templates, wd := t.TempDir(), t.TempDir()
	template := `backend: codex
instructions: AGENTS.md
inherit: [instructions, mcp, skills, settings]
startup:
  command: codex -c forced_login_method=chatgpt --sandbox read-only --enable shell_tool
  ready_pattern: 'for shortcuts'
  ready_timeout: 120s
transcript:
  format: codex
`
	require.NoError(t, os.WriteFile(filepath.Join(templates, "reader.yaml"), []byte(template), 0600))
	reg := registry.New()
	f := compiledBackends().newProfileFiles(t.TempDir(), templates, o, reg, compiledBackends().checkProfile)
	text, err := f.Draft(local.ProfileDraftJSON{Name: "critic", Profile: "reader", Workdir: wd, Tags: []string{"books"}})
	require.NoError(t, err)
	_, err = f.Create(text)
	require.NoError(t, err)
	p, _, ok := reg.Lookup("critic")
	require.True(t, ok)
	require.Equal(t, "AGENTS.md", p.Instructions)
	require.NoError(t, o.CheckSkillsDelivered(p))
	require.NoError(t, os.WriteFile(filepath.Join(wd, p.Instructions), []byte("Review books.\n"), 0600))
	d := skillDeliverer{o: fixed(o), ids: sourced{}}
	_, problems := d.deliver(p, false)
	require.Empty(t, problems)
	b, err := os.ReadFile(filepath.Join(wd, p.Instructions))
	require.NoError(t, err)
	require.Contains(t, string(b), "Review books.")
	require.Contains(t, string(b), ".pao/skills/review.md")
	require.NoFileExists(t, filepath.Join(wd, ".pao/skills/other.md"))
	p.Tags = nil
	_, problems = d.deliver(p, true)
	require.Empty(t, problems)
	require.NoFileExists(t, filepath.Join(wd, ".pao/skills/review.md"))
	b, err = os.ReadFile(filepath.Join(wd, p.Instructions))
	require.NoError(t, err)
	require.Equal(t, "Review books.\n", string(b))
}

func TestAssignedAgentHomes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f, reg, _ := profileSetup(t)
	f.orch.StateDir = t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(f.templates, "cx.yaml"), []byte(`backend: codex
inherit: [instructions, mcp, skills, settings]
startup:
  command: codex --sandbox workspace-write
  ready_pattern: 'for shortcuts'
  ready_timeout: 120s
transcript:
  format: codex
`), 0600))
	var dirs, transcripts []string
	for _, profile := range []string{"cc", "cx"} {
		for _, suffix := range []string{"-one", "_one"} {
			name := profile + suffix
			text, err := f.Draft(local.ProfileDraftJSON{Name: name, Profile: profile})
			require.NoError(t, err)
			require.NotContains(t, text, "workdir:")
			require.NotContains(t, text, "transcript:")
			_, err = f.Create(text)
			require.NoError(t, err)
			p, _, ok := reg.Lookup(name)
			require.True(t, ok)
			require.True(t, p.AssignedHome)
			require.Equal(t, filepath.Join(f.orch.StateDir, "homes"), filepath.Dir(p.Workdir))
			require.NoDirExists(t, p.Workdir)
			require.NotContains(t, dirs, p.Workdir)
			require.NotContains(t, transcripts, p.Transcript.Path)
			dirs = append(dirs, p.Workdir)
			transcripts = append(transcripts, p.Transcript.Path)
			reloaded, err := f.parse([]byte(text))
			require.NoError(t, err)
			require.Equal(t, p.Workdir, reloaded.Workdir)
			require.Equal(t, p.Transcript.Path, reloaded.Transcript.Path)
			changed, err := f.parse([]byte(strings.ReplaceAll(text, "alice", "bob")))
			require.NoError(t, err)
			require.NotEqual(t, p.Workdir, changed.Workdir)
			wd := t.TempDir()
			explicit, err := f.parse([]byte(text + "workdir: " + wd + "\n"))
			require.NoError(t, err)
			require.False(t, explicit.AssignedHome)
			require.Equal(t, wd, explicit.Workdir)
			home, err := os.UserHomeDir()
			require.NoError(t, err)
			require.Equal(t, builtin.Table().TranscriptDirs()[explicit.Transcript.Format](home, explicit), explicit.Transcript.Path)
		}
	}
}

func TestAssignedAgentHomeRefusesLinks(t *testing.T) {
	for _, parent := range []bool{false, true} {
		root := filepath.Join(t.TempDir(), "homes")
		dir := filepath.Join(root, "agent")
		target := t.TempDir()
		path := root
		if !parent {
			require.NoError(t, os.Mkdir(root, 0700))
			path = dir
		}
		require.NoError(t, os.Symlink(target, path))
		require.Error(t, checkAssignedHome(core.Profile{AssignedHome: true, Workdir: dir}, true))
		files, err := os.ReadDir(target)
		require.NoError(t, err)
		require.Empty(t, files)
	}
}
