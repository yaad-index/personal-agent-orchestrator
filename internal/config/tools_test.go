package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func withDefaults(t *testing.T, defaults string, profiles map[string]string) string {
	t.Helper()
	path := setup(t, profiles)
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	write(t, path, string(b)+defaults)
	return path
}

// templatesOf reads the templates of the node cfg was loaded for.
func templatesOf(t *testing.T, cfg *Config) Templates {
	t.Helper()
	tm, err := LoadTemplates(cfg.Orchestrator.ProfilesDir)
	require.NoError(t, err)
	return tm
}

func TestProfileDefaultsAndAProfilesOwnToolsAreRead(t *testing.T) {
	path := withDefaults(t, "profile_defaults:\n  tools:\n    disable: [AskUserQuestion, EnterPlanMode, ExitPlanMode]\n", map[string]string{
		"a.yaml": ccTemplate,
		"b.yaml": ccTemplate + "tools:\n  disable: [Bash]\n",
		"c.yaml": ccTemplate + "tools:\n  disable: []\n",
	})
	cfg, err := Load(path)
	require.NoError(t, err)
	require.NotNil(t, cfg.Orchestrator.ProfileDefaults.Tools.Disable)
	assert.Equal(t, []string{"AskUserQuestion", "EnterPlanMode", "ExitPlanMode"}, *cfg.Orchestrator.ProfileDefaults.Tools.Disable)

	tm := templatesOf(t, cfg)
	a, b, c := tm["a"], tm["b"], tm["c"]
	assert.Nil(t, a.Tools.Disable, "a profile that names nothing is left unset, so the default applies")
	assert.Equal(t, []string{"Bash"}, b.DisabledTools())
	require.NotNil(t, c.Tools.Disable, "an empty list is set: it turns the default off")
	assert.Empty(t, *c.Tools.Disable)

	d := cfg.Orchestrator.ProfileDefaults.Tools
	assert.Equal(t, []string{"AskUserQuestion", "EnterPlanMode", "ExitPlanMode"}, a.WithToolDefaults(d).DisabledTools())
	assert.Equal(t, []string{"Bash"}, b.WithToolDefaults(d).DisabledTools(), "a profile's own list replaces the default")
	assert.Empty(t, c.WithToolDefaults(d).DisabledTools())
}

func TestNoDefaultsIsNoTool(t *testing.T) {
	cfg, err := Load(setup(t, map[string]string{"a.yaml": ccTemplate}))
	require.NoError(t, err)
	assert.Empty(t, templatesOf(t, cfg)["a"].WithToolDefaults(cfg.Orchestrator.ProfileDefaults.Tools).DisabledTools(),
		"without profile_defaults, pao turns nothing off on its own: it is configuration, not code")
}

func TestToolNamesAreChecked(t *testing.T) {
	for name, list := range map[string]string{
		"empty":   `[""]`,
		"padded":  `[" Bash"]`,
		"control": `["Bash\u0007"]`,
		"twice":   `[Bash, Bash]`,
	} {
		path := withDefaults(t, "profile_defaults:\n  tools:\n    disable: "+list+"\n", map[string]string{"a.yaml": ccTemplate})
		_, err := Load(path)
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), "profile_defaults.tools", name)

		_, err = ParseProfile([]byte(agentProfile+"tools:\n  disable: "+list+"\n"), Orchestrator{})
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), "tools: disable", name)
	}
	_, err := Load(setup(t, map[string]string{"a.yaml": ccTemplate + "tools:\n  enable: [Bash]\n"}))
	assert.Error(t, err, "an unknown key under tools is refused, not silently dropped")
}

func TestADefaultABackendCannotKeepIsRefusedAtLoad(t *testing.T) {
	other := "backend: other\ninherit: [instructions, mcp, skills, settings, memory]\n" + startup
	_, err := Load(setup(t, map[string]string{"o.yaml": other}))
	require.NoError(t, err, "a backend with no adapter runs a profile that inherits everything and turns nothing off")

	path := withDefaults(t, "profile_defaults:\n  tools:\n    disable: [AskUserQuestion]\n", map[string]string{"o.yaml": other})
	_, err = Load(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "with profile_defaults")
	assert.Contains(t, err.Error(), "cannot turn its tools off")

	path = withDefaults(t, "profile_defaults:\n  tools:\n    disable: [AskUserQuestion]\n", map[string]string{"o.yaml": other + "tools:\n  disable: []\n"})
	_, err = Load(path)
	assert.NoError(t, err, "its own empty list asks nothing of it")
}

func TestATemplateNoAgentRunsIsStillRefusedAtLoad(t *testing.T) {
	load := func(pao, tmpl string) error {
		dir := t.TempDir()
		path := filepath.Join(dir, "pao.yaml")
		writeRaw(t, path, "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n"+pao)
		writeRaw(t, filepath.Join(dir, "profiles", "o.yaml"), tmpl)
		_, err := Load(path)
		return err
	}
	other := "backend: other\ninherit: [instructions, mcp, skills, settings, memory]\nstartup:\n  command: run\n  ready_pattern: R\n  ready_timeout: 5s\ntranscript:\n  format: claude-code\n"
	require.NoError(t, load("", other), "a template its backend can run loads, with no agent on it")

	err := load("profile_defaults:\n  tools:\n    disable: [AskUserQuestion]\n", other)
	require.Error(t, err, "the node's default tools apply to a template before any agent runs on it")
	assert.Contains(t, err.Error(), `template "o"`)
	assert.Contains(t, err.Error(), "cannot turn its tools off")

	err = load("", other+"tools:\n  disable: [Bash]\n")
	require.Error(t, err, "a template's own tools.disable is held to its backend at load")
	assert.Contains(t, err.Error(), `template "o"`)

	// a codex template shares its account owner's login (ADR-0146): it is
	// held to its backend as an agent started from it is
	const work = "accounts:\n  - name: work\n    metered: true\n    reader: codex-subscription\n    workspace_id: 11111111-1111-4111-8111-111111111111\n    login_owner: alice\n"
	codex := "backend: codex\naccount: work\nshare_login: true\ninherit: [instructions, mcp, skills, settings]\nstartup:\n  command: codex -c forced_login_method=chatgpt\n  ready_pattern: R\n  ready_timeout: 5s\ntranscript:\n  format: codex\n"
	const defaults = "profile_defaults:\n  tools:\n    disable: [Bash]\n"
	require.NoError(t, load(work+"profile_defaults:\n  tools:\n    disable: [view_image]\n", codex))
	require.ErrorContains(t, load(work+defaults, codex), "Bash")
	require.NoError(t, load(work+defaults, codex+"tools:\n  disable: []\n"))
	err = load(work, strings.Replace(codex, "share_login: true\n", "", 1))
	require.ErrorContains(t, err, "share_login", "a codex template that does not share the login is refused at load")
	assert.Contains(t, err.Error(), `template "o"`)
}

func TestAllOffAndAKeptListAreReadAndReplaceTheDefault(t *testing.T) {
	path := withDefaults(t, "profile_defaults:\n  tools:\n    disable: all\n", map[string]string{
		"a.yaml": ccTemplate,
		"b.yaml": ccTemplate + "tools:\n  keep: [Read, Grep]\n",
		"c.yaml": ccTemplate + "tools:\n  disable: [Bash]\n",
	})
	cfg, err := Load(path)
	require.NoError(t, err)
	d := cfg.Orchestrator.ProfileDefaults.Tools
	assert.True(t, d.All)
	tm := templatesOf(t, cfg)
	a, b, c := tm["a"].WithToolDefaults(d), tm["b"].WithToolDefaults(d), tm["c"].WithToolDefaults(d)
	on, keeps := a.KeptTools()
	assert.True(t, keeps)
	assert.Empty(t, on, "all off by default")
	on, keeps = b.KeptTools()
	assert.True(t, keeps)
	assert.Equal(t, []string{"Read", "Grep"}, on, "its own kept list replaces the default")
	_, keeps = c.KeptTools()
	assert.False(t, keeps, "so does its own disable list")
	assert.Equal(t, []string{"Bash"}, c.DisabledTools())
}

func TestAToolsFormIsOneFormOfKnownNames(t *testing.T) {
	for name, c := range map[string]struct{ tools, want string }{
		"both":         {"keep: [Read]\n  disable: [Bash]", "give keep or disable, not both"},
		"all and keep": {"keep: [Read]\n  disable: all", "give keep or disable, not both"},
		"another word": {"disable: none", `"none" is neither a list of tool names nor all`},
		"keep twice":   {"keep: [Read, Read]", `keep: "Read" is listed twice`},
		"keep empty":   {`keep: [""]`, `keep: "" is not a tool name`},
		"keep a rule":  {`keep: ["Bash(git *)"]`, `keep: "Bash(git *)" is a rule, not a tool name`},
		"unknown":      {"keep: [Read, Grepp]", `tools.keep names "Grepp", which is not a built-in tool of the "claude-code" backend as pao lists them for Claude Code 2.1.354: a tool newer than that needs pao to list it`},
		"unknown off":  {"disable: [Readd]", `tools.disable names "Readd"`},
	} {
		_, err := ParseProfile([]byte(agentProfile+"tools:\n  "+c.tools+"\n"), Orchestrator{})
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), c.want, name)
	}
	_, err := Load(setup(t, map[string]string{"a.yaml": ccTemplate + "tools:\n  disable: [\"Bash(rm *)\", AskUserQuestion]\n"}))
	require.NoError(t, err, "a deny rule for a listed tool loads as it did")
	_, err = Load(setup(t, map[string]string{"a.yaml": ccTemplate + "tools:\n  keep: []\n"}))
	require.NoError(t, err, "an empty kept list is every tool off")
}
