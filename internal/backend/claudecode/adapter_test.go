package claudecode

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/proxy"
)

var launch = backend.Launch{MCPServer: "pao", Hook: "'/opt/pao it''s' hook", HookTimeout: 11 * time.Minute, Home: "/home/u"}

// launched runs the command a profile is started with through a shell, with
// printf as the program, and returns the arguments the program was given and
// the environment entries the adapter adds.
func launched(t *testing.T, p core.Profile) ([]string, []string) {
	t.Helper()
	p.Startup.Command = `printf '%s\0'`
	s, err := Adapter{}.Command(p, launch)
	require.NoError(t, err)
	out, err := exec.Command("sh", "-c", s.Command).Output()
	require.NoError(t, err, "the command does not run: %s", s.Command)
	return strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00"), s.Env
}

func value(t *testing.T, args []string, opt string) string {
	t.Helper()
	i := slices.Index(args, opt)
	require.GreaterOrEqual(t, i, 0, "no %s in %q", opt, args)
	require.Less(t, i+1, len(args))
	return args[i+1]
}

type settings struct {
	Hooks struct {
		PreToolUse []struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Type    string `json:"type"`
				Command string `json:"command"`
				Timeout int    `json:"timeout"`
			} `json:"hooks"`
		} `json:"PreToolUse"`
	} `json:"hooks"`
	Excludes    []string `json:"claudeMdExcludes"`
	AutoMemory  *bool    `json:"autoMemoryEnabled"`
	Permissions struct {
		Deny []string `json:"deny"`
	} `json:"permissions"`
}

func settingsOf(t *testing.T, args []string) settings {
	t.Helper()
	var s settings
	require.NoError(t, json.Unmarshal([]byte(value(t, args, "--settings")), &s))
	return s
}

func TestByDefaultTheAgentLoadsOnlyItsProfileAndPao(t *testing.T) {
	p := core.Profile{Name: "a", Backend: Name, Workdir: "/srv/agents/a"}
	args, env := launched(t, p)

	assert.Contains(t, args, "--strict-mcp-config", "mcp")
	assert.NotContains(t, args, "--disable-slash-commands", "slash commands stay on: pao compacts through one (ADR-0117 point 1)")
	assert.Contains(t, env, "CLAUDE_CODE_SYNC_SKILLS=0", "skills synced from the account")
	assert.Equal(t, "project,local", value(t, args, "--setting-sources"), "settings")
	assert.Contains(t, env, "CLAUDE_CODE_SYNC_PLUGINS=0", "plugins synced from the account")
	assert.Len(t, env, 2, "and nothing else")

	s := settingsOf(t, args)
	require.NotNil(t, s.AutoMemory, "memory")
	assert.False(t, *s.AutoMemory)
	assert.Equal(t, Excludes("/home/u", "/srv/agents/a"), s.Excludes, "instructions")

	require.Len(t, s.Hooks.PreToolUse, 1)
	assert.Equal(t, "*", s.Hooks.PreToolUse[0].Matcher)
	require.Len(t, s.Hooks.PreToolUse[0].Hooks, 1)
	h := s.Hooks.PreToolUse[0].Hooks[0]
	assert.Equal(t, "command", h.Type)
	assert.Equal(t, launch.Hook+" || exit 2", h.Command, "the hook command reaches the backend as given, made to block on any failure")
	assert.Equal(t, 660, h.Timeout)

	var mcp struct {
		Servers map[string]struct {
			Type    string            `json:"type"`
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"mcpServers"`
	}
	require.NoError(t, json.Unmarshal([]byte(value(t, args, "--mcp-config")), &mcp))
	require.Len(t, mcp.Servers, 1)
	srv, ok := mcp.Servers["pao"]
	require.True(t, ok)
	assert.Equal(t, "http", srv.Type)
	assert.Equal(t, "${PAO_MCP_URL}", srv.URL)
	assert.Equal(t, "Bearer ${PAO_AGENT_TOKEN}", srv.Headers["Authorization"], "a reference to the environment, never a token")
}

func TestEachInheritedCategoryDropsExactlyItsOwnOption(t *testing.T) {
	base := core.Profile{Name: "a", Backend: Name, Workdir: "/srv/agents/a"}
	// Each way a category is shut out, by the category it belongs to.
	type signal struct {
		c  backend.Category
		on func(args, env []string) bool
	}
	signals := map[string]signal{
		"claudeMdExcludes":           {backend.Instructions, func(a, _ []string) bool { return settingsOf(t, a).Excludes != nil }},
		"--strict-mcp-config":        {backend.MCP, func(a, _ []string) bool { return slices.Contains(a, "--strict-mcp-config") }},
		"--disable-slash-commands":   {"", func(a, _ []string) bool { return slices.Contains(a, "--disable-slash-commands") }},
		"CLAUDE_CODE_SYNC_SKILLS=0":  {backend.Skills, func(_, e []string) bool { return slices.Contains(e, "CLAUDE_CODE_SYNC_SKILLS=0") }},
		"--setting-sources":          {backend.Settings, func(a, _ []string) bool { return slices.Contains(a, "--setting-sources") }},
		"CLAUDE_CODE_SYNC_PLUGINS=0": {backend.Settings, func(_, e []string) bool { return slices.Contains(e, "CLAUDE_CODE_SYNC_PLUGINS=0") }},
		"autoMemoryEnabled":          {backend.Memory, func(a, _ []string) bool { return settingsOf(t, a).AutoMemory != nil }},
	}
	for _, c := range backend.Categories {
		p := base
		p.Inherit = []string{string(c)}
		args, env := launched(t, p)
		for name, s := range signals {
			assert.Equal(t, s.c != "" && s.c != c, s.on(args, env), "inherit %s: is %s set", c, name)
		}
	}

	p := base
	for _, c := range backend.Categories {
		p.Inherit = append(p.Inherit, string(c))
	}
	args, env := launched(t, p)
	for name, s := range signals {
		assert.False(t, s.on(args, env), "inheriting everything still sets %s", name)
	}
	assert.NotEmpty(t, value(t, args, "--mcp-config"), "pao's MCP configuration is given whatever is inherited")
	assert.Len(t, settingsOf(t, args).Hooks.PreToolUse, 1, "and pao's gate hook")
}

// TestSkillsAreKeptOutByWhatLoadsNotByTurningCommandsOff pins ADR-0117: a
// profile not inheriting skills has the user's skills and commands folders
// hidden when confined (point 2), and one that reads the user setting source,
// through which Claude Code reads those folders, may not run unconfined
// (point 3). A profile still may not turn slash commands off itself: the
// compact command pao types would go with them.
func TestSkillsAreKeptOutByWhatLoadsNotByTurningCommandsOff(t *testing.T) {
	hides := []string{"/home/u/.claude/skills", "/home/u/.claude/commands"}
	table := backend.Table{Name: Adapter{}}
	for _, c := range []struct {
		inherit  []string
		hidden   bool
		confined bool
	}{
		{nil, true, false},
		{[]string{"settings"}, true, true},
		{[]string{"skills"}, false, false},
		{[]string{"skills", "settings"}, false, false},
		{[]string{"mcp", "memory"}, true, false},
	} {
		p := core.Profile{Name: "a", Backend: Name, Workdir: "/srv/agents/a", Inherit: c.inherit}
		if c.hidden {
			assert.Equal(t, hides, table.HomeHides(p, "/home/u"), "inherit %v", c.inherit)
		} else {
			assert.Empty(t, table.HomeHides(p, "/home/u"), "inherit %v", c.inherit)
		}
		err := table.CheckUnconfined(p)
		if !c.confined {
			assert.NoError(t, err, "inherit %v", c.inherit)
			continue
		}
		assert.EqualError(t, err, `the "claude-code" backend adapter cannot shut out skills, which the profile does not inherit, from an agent that runs unconfined: confine the agent, add it to inherit, or stop inheriting settings`)
		require.NoError(t, table.Check(p), "confined, it may run: Check does not know where it runs")
	}
	assert.Empty(t, backend.Table{"other": Adapter{}}.HomeHides(core.Profile{Backend: "none"}, "/home/u"), "a backend with no adapter hides nothing")
	assert.NoError(t, backend.Table{}.CheckUnconfined(core.Profile{Backend: Name, Inherit: []string{"settings"}}))

	p := core.Profile{Name: "a", Backend: Name, Workdir: "/w", Startup: core.Startup{Command: "claude --disable-slash-commands"}}
	assert.ErrorContains(t, table.Check(p), "--disable-slash-commands", "still owned")
}

func TestTheAdapterRefusesToStartWithoutAGateHook(t *testing.T) {
	p := core.Profile{Name: "a", Backend: Name, Workdir: "/w", Startup: core.Startup{Command: "claude"}}
	l := launch
	l.Hook = ""
	_, err := Adapter{}.Command(p, l)
	assert.ErrorIs(t, err, backend.ErrNoHook)
}

func TestTheOptionsTheAdapterOwnsAreFoundAsWords(t *testing.T) {
	a := Adapter{}
	for _, o := range owned {
		assert.Equal(t, []string{o}, a.Owned("claude --model x "+o+" v"), o)
		assert.Equal(t, []string{o}, a.Owned("claude "+o+"=v"), o+"=")
		assert.Equal(t, []string{o}, a.Owned(`claude "`+o+`" v`), "quoted "+o)
	}
	assert.Empty(t, a.Owned("claude --model m --append-system-prompt 'be brief'"))
	assert.Equal(t, []string{"--setting-sources"}, a.Owned("claude --setting-sources user"), "--settings is not --setting-sources")
	assert.Equal(t, []string{"--strict-mcp-config"}, a.Owned("claude --strict-mcp-config"), "--mcp-config is not --strict-mcp-config")
	assert.Empty(t, a.Owned("claude --settingsx --mcp-configs"))
	assert.Equal(t, []string{"CLAUDE_CODE_SYNC_PLUGINS"}, a.Owned("CLAUDE_CODE_SYNC_PLUGINS=1 claude"), "a switch the adapter sets, set by the profile")
	assert.Equal(t, []string{"CLAUDE_CODE_SYNC_SKILLS"}, a.Owned("env CLAUDE_CODE_SYNC_SKILLS=1 claude"))
	assert.Empty(t, a.Owned("CLAUDE_CODE_SYNC_PLUGINS_MCP_TIMEOUT_MS=9 claude"), "a longer name is another variable")
}

func TestExcludesCoverEveryDirectoryAboveTheWorkdirAndTheUsersOwn(t *testing.T) {
	got := Excludes("/home/u", "/home/u/agents/a")
	assert.Equal(t, []string{
		"/home/u/.claude/CLAUDE*.md", "/home/u/.claude/rules/**",
		"/home/u/agents/CLAUDE*.md", "/home/u/agents/.claude/CLAUDE*.md", "/home/u/agents/.claude/rules/**",
		"/home/u/CLAUDE*.md",
		"/home/CLAUDE*.md", "/home/.claude/CLAUDE*.md", "/home/.claude/rules/**",
		"/CLAUDE*.md", "/.claude/CLAUDE*.md", "/.claude/rules/**",
	}, got)
	for _, p := range got {
		assert.False(t, strings.HasPrefix(p, "/home/u/agents/a/"), "the workdir's own %s is not shut out", p)
	}
}

func TestExcludesCoverTheWorkdirThroughASymlinkAndEscapeGlobCharacters(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	real := filepath.Join(root, "re[al]", "a")
	require.NoError(t, os.MkdirAll(real, 0o755))
	link := filepath.Join(root, "link")
	require.NoError(t, os.Symlink(filepath.Join(root, "re[al]"), link))

	got := Excludes("/nohome", filepath.Join(link, "a"))
	assert.Contains(t, got, globEscape(link)+"/CLAUDE*.md", "the path as given")
	assert.Contains(t, got, globEscape(filepath.Join(root, "re[al]"))+"/CLAUDE*.md", "the path with its links resolved")
	assert.Contains(t, got, globEscape(root)+`/re\[al\]/CLAUDE*.md`)
}

// trustPane is Claude Code's first-run question as a node's pane showed it.
const trustPane = `────────────────────────────────────────────────────────────────────────────────
 Accessing workspace:

 /srv/agents/governor

 Quick safety check: Is this a project you created or one you trust? (Like your
 own code, a well-known open source project, or work from your team). If not,
 take a moment to review what's in this folder first.

 Claude Code'll be able to read, edit, and execute files here.

 Trusting this folder loads .mcp.json here or above (MCP servers).
 Security guide

 ❯ No, exit
   Yes, I trust this folder

 Enter to confirm · Esc to cancel
`

// trustPane2_1_353 is the question as Claude Code 2.1.353 draws it, captured
// from the real CLI with its working directory replaced.
func trustPane2_1_353(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "trust-2.1.353.txt"))
	require.NoError(t, err)
	return string(b)
}

// cursorOn moves the menu's cursor in pane from the No option to the Yes one.
func cursorOn(t *testing.T, pane string) string {
	t.Helper()
	out := strings.Replace(strings.Replace(pane, " ❯ No, exit", "   No, exit", 1), "   Yes, I trust this folder", " ❯ Yes, I trust this folder", 1)
	require.NotEqual(t, pane, out)
	return out
}

// answering returns the keys the prompts send for pane, and fails when more
// than one prompt claims it.
func answering(t *testing.T, ps []backend.Prompt, pane string) []string {
	t.Helper()
	var keys []string
	n := 0
	for _, q := range ps {
		if q.Pattern.MatchString(pane) {
			keys = q.Keys
			n++
		}
	}
	require.LessOrEqual(t, n, 1, "one state, one answer")
	return keys
}

func TestTheTrustQuestionIsAnsweredWithYesByWhereTheCursorIs(t *testing.T) {
	ps := Adapter{}.Prompts(core.Profile{Name: "a"})
	require.Len(t, ps, 3)
	for name, pane := range map[string]string{"older wording": trustPane, "2.1.353": trustPane2_1_353(t)} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, []string{"Down"}, answering(t, ps, pane), "with the cursor on No, move down to Yes")
			assert.Equal(t, []string{"Enter"}, answering(t, ps, cursorOn(t, pane)), "with the cursor on Yes, confirm")
		})
	}

	t.Run("Yes above No", func(t *testing.T) {
		pane := "Trust this folder?\n\n ❯ 1. Yes, proceed\n   2. No, exit\n"
		assert.Equal(t, []string{"Enter"}, answering(t, ps, pane))
		pane = "Trust this folder?\n\n   1. Yes, proceed\n ❯ 2. No, exit\n"
		assert.Equal(t, []string{"Up"}, answering(t, ps, pane), "with the cursor on No below Yes, move up")
	})

	for _, q := range ps {
		assert.Equal(t, 10, q.Tries, "a lost key is sent again")
		assert.NotContains(t, q.Keys, "y", "never a key that types into the prompt")
	}
	for name, pane := range map[string]string{
		"the ready prompt":                 "❯ Try \"refactor <filepath>\"\n  ⏵⏵ auto mode on",
		"the question quoted in a message": "[alice]: Is this a project you created or one you trust? ❯ Yes, I trust this folder",
		"a menu that is not about trust":   "Do you want to proceed?\n ❯ No, exit\n   Yes, go on\n",
		"no question, only options":        " ❯ No, exit\n   Yes, I trust this folder\n",
		"trust named, nothing asked":       "Trusted folders are listed in settings.\n ❯ No, exit\n   Yes, continue\n",
		"an option that only starts as No": "Trust this folder?\n ❯ Notify me later\n   Yes, I trust this folder\n",
		"a quoted menu inside a line":      "[alice]: Trust this folder? ❯ No, exit\n   Yes, I trust this folder\n",
	} {
		assert.Nil(t, answering(t, ps, pane), name)
	}
}

func TestAProvisionedDirectorysSettingsAreNotLoaded(t *testing.T) {
	p := core.Profile{Name: "tmp", Backend: Name, Workdir: "/srv/agents/tmp", Provisioned: true}
	args, env := launched(t, p)
	assert.Equal(t, "", value(t, args, "--setting-sources"), "no setting source at all: nothing from the directory, nothing of the user's")
	assert.Contains(t, env, "CLAUDE_CODE_SYNC_PLUGINS=0")
	assert.Equal(t, 1, strings.Count(strings.Join(args, "\x00"), "--setting-sources"), "given once")

	p.Inherit = []string{"settings"}
	args, env = launched(t, p)
	assert.Equal(t, "user", value(t, args, "--setting-sources"), "inheriting settings opens the user's own, still nothing from the directory")
	assert.NotContains(t, env, "CLAUDE_CODE_SYNC_PLUGINS=0")

	ps := Adapter{}.Prompts(core.Profile{Name: "tmp", Provisioned: true})
	assert.Len(t, ps, 3, "its trust question may be answered: nothing in the directory is loaded")
}

func TestAConfiguredAgentStillLoadsItsOwnDirectorysSettings(t *testing.T) {
	args, _ := launched(t, core.Profile{Name: "a", Backend: Name, Workdir: "/srv/agents/a"})
	assert.Equal(t, "project,local", value(t, args, "--setting-sources"))
	args, _ = launched(t, core.Profile{Name: "a", Backend: Name, Workdir: "/srv/agents/a", Inherit: []string{"settings"}})
	assert.NotContains(t, args, "--setting-sources", "inheriting settings opens every source, as before")
}

func TestTheBackendPassesItsModelsHostBehindTheEgressPlane(t *testing.T) {
	hosts := Adapter{}.PassHosts(core.Profile{})
	assert.Equal(t, []string{APIHost}, hosts)
	require.NoError(t, proxy.CheckHost(APIHost), "a host the proxy accepts")
	var _ backend.Egresser = Adapter{}
}

func TestAProfilesDisabledToolsAreDeniedAndNothingElse(t *testing.T) {
	off := []string{"AskUserQuestion", "Bash"}
	p := core.Profile{Name: "a", Backend: Name, Workdir: "/srv/agents/a", Tools: core.Tools{Disable: &off}}
	args, _ := launched(t, p)
	assert.Equal(t, off, settingsOf(t, args).Permissions.Deny)

	empty := []string{}
	for _, tools := range []core.Tools{{}, {Disable: &empty}} {
		p.Tools = tools
		args, _ = launched(t, p)
		var raw map[string]any
		require.NoError(t, json.Unmarshal([]byte(value(t, args, "--settings")), &raw))
		assert.NotContains(t, raw, "permissions", "no tool turned off, nothing denied")
		assert.NotContains(t, args, "--tools", "nor any tool list")
	}
	var _ backend.ToolDisabler = Adapter{}

	withSearch := []string{"Bash(git push *)", "ToolSearch"}
	p.Tools = core.Tools{Disable: &withSearch}
	args, _ = launched(t, p)
	assert.Equal(t, []string{"Bash(git push *)"}, settingsOf(t, args).Permissions.Deny, "a rule is denied as given; the tool pao needs is not")
	assert.NotContains(t, args, "--tools")
}

func TestAllOffOrAKeptListStartsWithOnlyThoseAndTheToolPaoNeeds(t *testing.T) {
	keep := []string{"Read", "Grep"}
	for name, c := range map[string]struct {
		tools core.Tools
		want  string
	}{
		"all":  {core.Tools{All: true}, "ToolSearch"},
		"keep": {core.Tools{Keep: &keep}, "Grep,Read,ToolSearch"},
	} {
		p := core.Profile{Name: "a", Backend: Name, Workdir: "/srv/agents/a", Tools: c.tools}
		args, _ := launched(t, p)
		assert.Equal(t, c.want, value(t, args, "--tools"), name)
		var raw map[string]any
		require.NoError(t, json.Unmarshal([]byte(value(t, args, "--settings")), &raw))
		assert.NotContains(t, raw, "permissions", "%s: what is left out is never started, so nothing is denied", name)
	}
}

func TestAProfileCannotSetTheToolListItself(t *testing.T) {
	assert.Equal(t, []string{"--tools"}, Adapter{}.Owned("claude --tools Read"))
	assert.Equal(t, []string{"--tools"}, Adapter{}.Owned("claude --tools=Read"))
	assert.Empty(t, Adapter{}.Owned("claude --allowedTools Read"))
}

func TestTheToolListIsListedOnceWithTheToolPaoNeedsInIt(t *testing.T) {
	assert.True(t, slices.IsSorted(builtinTools), "kept sorted, so a bump is a readable diff")
	assert.Len(t, slices.Compact(slices.Clone(builtinTools)), len(builtinTools))
	for _, n := range paoNeeds {
		assert.Contains(t, builtinTools, n)
	}
	for _, n := range []string{"AskUserQuestion", "EnterPlanMode", "ExitPlanMode"} {
		assert.Contains(t, builtinTools, n, "the starter configuration's default names it")
	}
}

// Claude Code keeps nothing of an agent's in the user's home: its state is
// in the agent's own home, so no backend binds the user's.
func TestClaudeCodeBindsNothingOfTheUsersHome(t *testing.T) {
	table := backend.Table{"claude-code": Adapter{}}
	rw, ro := table.HomeBinds(core.Profile{Backend: "claude-code"}, "/home/u")
	assert.Empty(t, rw)
	assert.Empty(t, ro)
}

// An agent whose tags give it a memory folder keeps its auto-memory there,
// given through --settings beside the hook; an agent with none is given no
// memory directory at all (ADR-0116 point 2).
func TestAMemoryFolderIsTheAgentsAutoMemoryDirectory(t *testing.T) {
	p := core.Profile{Name: "a", Backend: Name, Workdir: "/srv/agents/a", Startup: core.Startup{Command: `printf '%s\0'`}}
	l := launch
	l.Memory = "/srv/reviewer/memory"
	s, err := Adapter{}.Command(p, l)
	require.NoError(t, err)
	out, err := exec.Command("sh", "-c", s.Command).Output()
	require.NoError(t, err)
	args := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	var raw map[string]any
	require.NoError(t, json.Unmarshal([]byte(value(t, args, "--settings")), &raw))
	assert.Equal(t, "/srv/reviewer/memory", raw["autoMemoryDirectory"])
	assert.Equal(t, true, raw["autoMemoryEnabled"], "on, though the user's own memory is not inherited")
	assert.Contains(t, raw, "hooks", "the gate's hook is still given")

	for _, inherit := range [][]string{nil, {string(backend.Memory)}} {
		p.Inherit = inherit
		args, _ = launched(t, p)
		raw = nil
		require.NoError(t, json.Unmarshal([]byte(value(t, args, "--settings")), &raw))
		assert.NotContains(t, raw, "autoMemoryDirectory", "no memory folder, no directory: %v", inherit)
	}
}

func TestResumeRecordedConversation(t *testing.T) {
	for name, temporary := range map[string]bool{"configured": false, "temporary": true} {
		t.Run(name, func(t *testing.T) {
			l := launch
			l.Home = t.TempDir()
			p := core.Profile{Name: "agent", Workdir: t.TempDir(), Provisioned: temporary}
			p.Transcript.Path = TranscriptDir(l.Home, p)
			require.NoError(t, os.MkdirAll(p.Transcript.Path, 0700))
			const id = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
			path := filepath.Join(p.Transcript.Path, id+".jsonl")
			require.NoError(t, os.WriteFile(path, []byte(`{"type":"user","sessionId":"`+id+`"}`+"\n"), 0600))
			a := Adapter{}
			got, err := a.ResumeSession(p, l)
			require.NoError(t, err)
			require.Equal(t, id, got)
			p.ResumeID = got
			s, err := a.Command(p, l)
			require.NoError(t, err)
			require.Contains(t, s.Command, "--resume")
			require.Contains(t, s.Command, id)
			require.NoError(t, os.Remove(path))
			_, err = a.Command(p, l)
			require.Error(t, err)
		})
	}
}
