package main

import (
	"go/ast"
	goparser "go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alecthomas/kong"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseVersion(t *testing.T) {
	parser, err := kong.New(&CLI{}, kong.Name("pao"))
	require.NoError(t, err)

	ctx, err := parser.Parse([]string{"version"})
	require.NoError(t, err)
	assert.Equal(t, "version", ctx.Command())
}

func TestBuildVersionNotEmpty(t *testing.T) {
	assert.NotEmpty(t, buildVersion())
	assert.True(t, strings.HasPrefix(versionLine(), buildVersion()))
}

func TestAnInjectedVersionWinsOverTheModulesOwn(t *testing.T) {
	old := version
	t.Cleanup(func() { version = old })
	version = "pao-v0.1.0-36-g13f6717"
	assert.Equal(t, "pao-v0.1.0-36-g13f6717", buildVersion())
}

func TestTheVersionLineNamesItsCommitAndBuildTime(t *testing.T) {
	assert.Equal(t, "v1", formatVersion("v1", "", "", false))
	assert.Equal(t, "v1 (commit 13f67178a640, built 2026-11-29T13:00:00Z)",
		formatVersion("v1", "13f67178a64052b168bc4609f3ace00f3531c780", "built 2026-11-29T13:00:00Z", false), "the commit shortened to 12")
	assert.Equal(t, "v1 (commit abc-dirty)", formatVersion("v1", "abc", "", true))
	assert.Equal(t, "v1 (committed 2026-11-29)", formatVersion("v1", "", "committed 2026-11-29", false))
}

const oldProfile = "name: a\nuser: op\ntags: [team]\nbackend: claude-code\nworkdir: /srv/a\nstartup:\n  command: run\n  ready_pattern: ready\n  ready_timeout: 30s\ntranscript:\n  format: claude-code\n  path: /tmp/t\n"

func TestConfigCheckRunsAgainstALoadableConfig(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "profiles"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "pao.yaml"), []byte("node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "profiles", "cc.yaml"), []byte("backend: claude-code\nstartup:\n  command: run\n  ready_pattern: ready\n  ready_timeout: 30s\ntranscript:\n  format: claude-code\n"), 0o600))
	assert.NoError(t, ConfigCheckCmd{Path: filepath.Join(dir, "pao.yaml")}.Run())
}

func TestConfigCheckRefusesAgentFilesAndSaysWhy(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "profiles"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "agents"), 0o755))
	path := filepath.Join(dir, "pao.yaml")
	require.NoError(t, os.WriteFile(path, []byte("node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "agents", "a.yaml"), []byte("name: a\nprofile: cc\nuser: op\n"), 0o600))

	var out strings.Builder
	err := ConfigCheckCmd{Path: path}.run(&out)
	require.Error(t, err, "nothing is migrated silently")
	assert.ErrorContains(t, err, "agent files are withdrawn")
	assert.ErrorContains(t, err, "every agent is started from a profile")
	assert.ErrorContains(t, err, filepath.Join(dir, "agents", "a.yaml"))
	assert.Empty(t, out.String(), "no ok line")

	require.NoError(t, os.Remove(filepath.Join(dir, "agents", "a.yaml")))
	require.NoError(t, os.WriteFile(path, []byte("node: n1\nprofiles_dir: profiles\nagents_dir: agents\nstate_dir: state\ntoken_env: PAO_TOKEN\n"), 0o600))
	assert.ErrorContains(t, ConfigCheckCmd{Path: path}.Run(), "agents_dir is set", "the setting itself is refused, empty or not")
}

func TestAnOldProfileFailsTheCheck(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "profiles"), 0o755))
	path := filepath.Join(dir, "pao.yaml")
	require.NoError(t, os.WriteFile(path, []byte("node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "profiles", "a.yaml"), []byte(oldProfile), 0o600))

	err := ConfigCheckCmd{Path: path}.Run()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "ADR-0065")
}

func TestConfigCheckValidatesEachProvidersAdapterOptions(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "profiles"), 0o755))
	path := filepath.Join(dir, "pao.yaml")
	conf := func(poll string) string {
		return "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\nproviders:\n  - name: chat\n    kind: bot\n    credential_env: PAO_CHECK_UNSET_TOKEN\n    options:\n      endpoint: https://api.example/bot{token}/{method}\n      poll_timeout: " + poll + "\nchannels:\n  - id: 1\n    name: chat\n    provider: chat\n    owner: alice\n    target: private\n"
	}

	require.NoError(t, os.WriteFile(path, []byte(conf("25")), 0o600))
	assert.NoError(t, ConfigCheckCmd{Path: path}.Run(), "whole seconds pass, with the credential unset")

	require.NoError(t, os.WriteFile(path, []byte(conf("25s")), 0o600))
	err := ConfigCheckCmd{Path: path}.Run()
	require.Error(t, err)
	assert.Contains(t, err.Error(), `provider "chat": option "poll_timeout" must be a whole number`)
}

// writeConfig writes a loadable orchestrator config naming PAO_RUN_TEST_TOKEN.
func writeConfig(t *testing.T, dir string) string {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "profiles"), 0o755))
	path := filepath.Join(dir, "pao.yaml")
	require.NoError(t, os.WriteFile(path, []byte("node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_RUN_TEST_TOKEN\n"), 0o600))
	return path
}

func TestEveryCommandLineParsesToItsCommand(t *testing.T) {
	for line, want := range map[string]string{
		"identity invite alice":                     "identity invite <subject>",
		"identity invite alice --ttl 1h":            "identity invite <subject>",
		"identity invites":                          "identity invites",
		"identity uninvite inv-1":                   "identity uninvite <id>",
		"inbound rejected":                          "inbound rejected",
		"channel default chat bee":                  "channel default <channel> <agent>",
		"channel default chat --clear":              "channel default <channel>",
		"channel defaults":                          "channel defaults",
		"access grant agent:a --agent b":            "access grant <subject>",
		"access revoke agent:a --tag t":             "access revoke <subject>",
		"access grants --subject agent:a":           "access grants",
		"access grant operator --tool-tag research": "access grant <subject>",
		"message bee hello":                         "message <agent> <text>",
	} {
		// A fresh parser per line: a process parses once, and a reused one keeps the
		// flags of the line before.
		parser, err := kong.New(&CLI{}, kong.Name("pao"))
		require.NoError(t, err)
		ctx, err := parser.Parse(strings.Fields(line))
		if assert.NoError(t, err, line) {
			assert.Equal(t, want, ctx.Command(), line)
		}
	}
}

// TestEveryRunnableCommandIsInTheTree finds each type in this package that
// has a Run method and requires it to be a command the parser can reach.
func TestEveryRunnableCommandIsInTheTree(t *testing.T) {
	parser, err := kong.New(&CLI{}, kong.Name("pao"))
	require.NoError(t, err)

	reachable := map[string]bool{}
	var walk func(*kong.Node)
	walk = func(n *kong.Node) {
		if n.Target.IsValid() {
			reachable[n.Target.Type().Name()] = true
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(parser.Model.Node)

	fset := token.NewFileSet()
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	var runnable []string
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := goparser.ParseFile(fset, f, nil, 0)
		require.NoError(t, err)
		for _, d := range file.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Recv == nil || fn.Name.Name != "Run" {
				continue
			}
			recv := fn.Recv.List[0].Type
			if star, ok := recv.(*ast.StarExpr); ok {
				recv = star.X
			}
			if id, ok := recv.(*ast.Ident); ok {
				runnable = append(runnable, id.Name)
			}
		}
	}
	require.NotEmpty(t, runnable)
	for _, name := range runnable {
		assert.True(t, reachable[name], "%s has a Run method but is not in the command tree", name)
	}
}

func TestConfigCheckChecksTheLaunchProfiles(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "skills")
	require.NoError(t, os.MkdirAll(src, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(src, "shelve.md"), []byte("# shelve\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(src, "index.yaml"), []byte("skills:\n  - {name: shelve, file: shelve.md, description: d}\n"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "profiles"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "profiles"), 0o755))
	path := filepath.Join(dir, "pao.yaml")
	require.NoError(t, os.WriteFile(path, []byte("node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n"+
		"accounts:\n  - name: local\n    metered: false\n"+
		"tags:\n  books:\n    skills: [shelve]\n"), 0o600))
	profile := func(extra string) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "profiles", "r.yaml"), []byte(extra+"backend: claude-code\ninstructions: CLAUDE.md\n"+
			"startup:\n  command: run\n  ready_pattern: R\n  ready_timeout: 5s\ntranscript:\n  format: claude-code\nworkdir:\n  files:\n    README.md: hi\n"), 0o600))
	}
	check := func() (string, error) {
		var out strings.Builder
		err := ConfigCheckCmd{Path: path}.run(&out)
		return out.String(), err
	}

	profile("account: local\n")
	out, err := check()
	require.NoError(t, err)
	assert.NotContains(t, out, "note:")

	profile("")
	out, err = check()
	require.NoError(t, err, "a profile with no account may still be spawned from by hand")
	assert.Contains(t, out, `note: profile "r"`)
	assert.Contains(t, out, "names no account: no task's one-off will start from it")

	profile("account: nope\n")
	_, err = check()
	assert.ErrorContains(t, err, `account "nope" is not a configured account`)
	assert.ErrorContains(t, err, "r.yaml")

	profile("tags: [unknown]\naccount: local\n")
	_, err = check()
	assert.ErrorContains(t, err, "tags")

	profile("account: local\nbogus: 1\n")
	_, err = check()
	assert.ErrorContains(t, err, "bogus", "a profile is read strictly")
}

// Exercise the published starter files unchanged before adding the second
// runtime. Substitute only the node user's home for this test machine.
func TestDocumentedRuntimeUpgrade(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	example := func(page, label string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join("..", "..", "docs", page+".md"))
		require.NoError(t, err)
		_, rest, ok := strings.Cut(string(data), "```yaml\n# "+label+"\n")
		require.True(t, ok, "missing %s in %s", label, page)
		body, _, ok := strings.Cut(rest, "\n```")
		require.True(t, ok)
		return strings.ReplaceAll(body, "/home/pao", dir) + "\n"
	}
	write := func(file, body string) {
		t.Helper()
		path := filepath.Join(dir, file)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0700))
		require.NoError(t, os.WriteFile(path, []byte(body), 0600))
	}
	check := func(want ...string) {
		t.Helper()
		var out strings.Builder
		require.NoError(t, (ConfigCheckCmd{Path: filepath.Join(dir, "pao.yaml")}).run(&out))
		for _, w := range want {
			require.Contains(t, out.String(), w)
		}
	}
	// The documented node names no agent: pao.yaml and profiles only, and
	// every agent is started from a profile (ADR-0146).
	base := example("getting-started", "pao.yaml")
	write("pao.yaml", base)
	write("profiles/claude-code.yaml", example("getting-started", "profiles/claude-code.yaml"))
	check(`ok: node "home"`, `note: profile "claude-code" (`, "names no account")
	write("pao.yaml", base+example("multi-runtime", "subscription accounts in pao.yaml"))
	write("profiles/codex.yaml", example("multi-runtime", "profiles/codex.yaml"))
	check(`ok: node "home"`)
	write("pao.yaml", base+example("multi-runtime", "subscription accounts in pao.yaml")+example("multi-runtime", "additions to pao.yaml"))
	check(`ok: node "home"`)
	// The agent files the docs once showed are refused, never read.
	write("agents/notes.yaml", "name: notes\nprofile: claude-code\n")
	var out strings.Builder
	err := (ConfigCheckCmd{Path: filepath.Join(dir, "pao.yaml")}).run(&out)
	require.ErrorContains(t, err, "agent files are withdrawn: every agent is started from a profile")
}

func TestConfigCheckRefusesTwoSecretsForOneVariable(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "profiles"), 0o755))
	path := filepath.Join(dir, "pao.yaml")
	conf := func(secrets string) {
		require.NoError(t, os.WriteFile(path, []byte("node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n"+
			"accounts:\n  - name: local\n    metered: false\nsecrets:\n"+secrets), 0o600))
	}
	token := func(name, tags string) string {
		return "  - name: " + name + "\n    env: PAO_" + strings.ToUpper(strings.ReplaceAll(name, "-", "_")) + "\n    tags: [" + tags + "]\n    inject:\n      hosts: [api.github.com]\n      env: GH_TOKEN\n"
	}
	check := func() error { return ConfigCheckCmd{Path: path}.run(io.Discard) }
	conf(token("tok-a", "user-a") + token("tok-b", "user-b"))
	require.NoError(t, check(), "one variable, one secret for each tag")

	conf(token("tok-a", "user-a") + token("tok-b", "user-a, user-b"))
	assert.ErrorContains(t, check(), `secrets "tok-a" and "tok-b" both set GH_TOKEN for the same agents`, "one tag gives the variable twice")

	conf(token("tok-a", "") + token("tok-b", ""))
	assert.ErrorContains(t, check(), "GH_TOKEN", "two secrets with no tags give every agent both")
}

func TestConfigCheckSaysWhichToolsPaoKeptOn(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "profiles"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "profiles"), 0o755))
	path := filepath.Join(dir, "pao.yaml")
	require.NoError(t, os.WriteFile(path, []byte("node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n"+
		"accounts:\n  - name: local\n    metered: false\n"), 0o600))
	const body = "  backend: claude-code\n  instructions: CLAUDE.md\n  startup:\n    command: run\n    ready_pattern: R\n    ready_timeout: 5s\n  transcript:\n    format: claude-code\n"
	tmpl := func(tools string) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "profiles", "t.yaml"), []byte(strings.ReplaceAll(body, "\n  ", "\n")[2:]+tools), 0o600))
	}
	profile := func(tools string) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "profiles", "r.yaml"), []byte("account: local\n"+strings.ReplaceAll(body+tools, "\n  ", "\n")[2:]+"workdir:\n  files:\n    README.md: hi\n"), 0o600))
	}
	check := func() string {
		var out strings.Builder
		require.NoError(t, ConfigCheckCmd{Path: path}.run(&out))
		return out.String()
	}

	tmpl("account: local\ntools:\n  keep: [Read]\n")
	profile("  tools:\n    disable: all\n")
	out := check()
	assert.Equal(t, 1, strings.Count(out, `note: profile "t" (`))
	assert.NotContains(t, out, "template")
	assert.Contains(t, out, `note: profile "r" (`)
	assert.Contains(t, out, "its tools setting would turn off ToolSearch")

	tmpl("account: local\ntools:\n  keep: [Read, ToolSearch]\n")
	profile("  tools:\n    disable: [Bash]\n")
	assert.NotContains(t, check(), "note:", "nothing kept that the form did not already leave on")

	b, err := os.ReadFile(path)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, append(b, "profile_defaults:\n  tools:\n    disable: all\n"...), 0o600))
	tmpl("account: local\n")
	out = check()
	assert.Contains(t, out, `note: profile "t" (`)
	assert.Contains(t, out, "its tools setting would turn off ToolSearch")
	assert.NotContains(t, out, `note: profile "r"`, "a profile's own form replaces the default")
}

func TestMigrateProfilesCommandPlansAndReportsWithoutWriting(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "pao.yaml")
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "profiles"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "sources"), 0o755))
	require.NoError(t, os.WriteFile(cfg, []byte("node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\nrecipes_dir: sources\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "sources", "weekly.yaml"), []byte("profile:\n  backend: claude-code\n  startup:\n    command: claude\n    ready_timeout: 60s\n  transcript:\n    format: claude-code\n"), 0o600))
	var out strings.Builder
	require.NoError(t, ConfigMigrateProfilesCmd{Path: cfg}.run(&out))
	assert.Contains(t, out.String(), "source weekly -> profile weekly (create)")
	assert.Contains(t, out.String(), "planned only")
	assert.NoFileExists(t, filepath.Join(dir, "profiles", "weekly.yaml"))
	require.Error(t, ConfigMigrateProfilesCmd{Path: cfg, Name: []string{"nonsense"}}.run(&out))
}

func TestMigrateWorkflowsCommandPlansAndReportsWithoutWriting(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "pao.yaml")
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "profiles"), 0o755))
	require.NoError(t, os.WriteFile(cfg, []byte("node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "profiles", "reviewer.yaml"), []byte(`backend: claude-code
model: sonnet
startup:
  command: "run-agent --model {model} --allow {tools}"
  ready_pattern: "READY>"
  ready_timeout: 30s
transcript:
  format: claude-code
workdir:
  files:
    README.md: hi
tools: [Read, Grep]
`), 0o600))
	var out strings.Builder
	require.NoError(t, ConfigMigrateWorkflowsCmd{Path: cfg}.run(&out))
	assert.Contains(t, out.String(), "profile reviewer -> profile claude-code-sonnet (create), tag reviewer, launch_tools Grep")
	assert.Contains(t, out.String(), "planned only")
	assert.NoFileExists(t, filepath.Join(dir, "profiles", "claude-code-sonnet.yaml"))
	require.Error(t, ConfigMigrateWorkflowsCmd{Path: cfg, Name: []string{"nonsense"}}.run(&out))
}

func TestConfigCheckReportsIndependentFailuresTogether(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		path := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	}
	write("node.yaml", `node: test
profiles_dir: launches
state_dir: state
token_env: TOKEN
message_window: -1
accounts: [{name: bad}, {name: another}]
channels: [{id: -1}, {id: -2}]
providers:
  - name: chat
    kind: bot
    credential_env: TOKEN
    options:
      endpoint: https://api.example/bot{token}/{method}
      poll_timeout: 25s
`)
	write("people/one/index.yaml", "skills: "+filepath.Join(dir, "personal")+"\n")
	write("personal/index.yaml", "unknown: true")
	write("people/two/index.yaml", "handles: {unknown: id}")
	write("people/two/routes.yaml", "defaults: {chat: withdrawn}")
	files := []string{"access.yaml", "people/one/channels.yaml", "people/one/routes.yaml", "people/one/trusted.yaml", "launches/a.yaml", "launches/b.yaml", "triggers/a.yaml", "triggers/b.yaml"}
	for _, file := range files {
		write(file, "unknown: true")
	}
	write("skills/index.yaml", "unknown: true")
	write("managed.yaml", "ignored_on_folder_layout: true")
	var out strings.Builder
	err := ConfigCheckCmd{Path: filepath.Join(dir, "node.yaml")}.run(&out)
	require.Error(t, err)
	assert.Empty(t, out.String())
	for _, want := range append(files, "message_window", "accounts[0]", "accounts[1]", "channels[0]", "channels[1]", "poll_timeout", "people/two/index.yaml", "people/two/routes.yaml", "personal: index.yaml", "skills: index.yaml") {
		assert.ErrorContains(t, err, want)
	}
	assert.NotContains(t, err.Error(), "managed.yaml")
	assert.NoDirExists(t, filepath.Join(dir, "state"))
}

func TestConfigCheckFindsSiblingsEvenWhenNodeCannotDecode(t *testing.T) {
	dir := t.TempDir()
	for _, file := range []string{"pao.yaml", "managed.yaml", "triggers/broken.yaml", "skills/index.yaml"} {
		path := filepath.Join(dir, file)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, []byte("bad: ["), 0o600))
	}
	err := ConfigCheckCmd{Path: filepath.Join(dir, "pao.yaml")}.run(io.Discard)
	for _, want := range []string{"pao.yaml", "managed.yaml", "triggers/broken.yaml", "skills: index.yaml"} {
		assert.ErrorContains(t, err, want)
	}
}
