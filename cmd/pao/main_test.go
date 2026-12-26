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
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "agents"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "pao.yaml"), []byte("node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "profiles", "cc.yaml"), []byte("backend: claude-code\nstartup:\n  command: run\n  ready_pattern: ready\n  ready_timeout: 30s\ntranscript:\n  format: claude-code\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "agents", "a.yaml"), []byte("name: a\nprofile: cc\nuser: op\ntranscript:\n  path: /tmp/t\n"), 0o600))

	assert.NoError(t, ConfigCheckCmd{Path: filepath.Join(dir, "pao.yaml")}.Run())

	require.NoError(t, os.WriteFile(filepath.Join(dir, "agents", "b.yaml"), []byte("name: a\nprofile: cc\nuser: op\ntranscript:\n  path: /tmp/t\n"), 0o600))
	assert.Error(t, ConfigCheckCmd{Path: filepath.Join(dir, "pao.yaml")}.Run(), "a duplicate agent name fails the check")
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

func TestConfigCheckLooksUpSkillsInTheNodesSource(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "skills")
	require.NoError(t, os.MkdirAll(src, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(src, "shelve.md"), []byte("# shelve\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(src, "index.yaml"), []byte("skills:\n  - {name: shelve, file: shelve.md, description: d}\n"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "profiles"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "pao.yaml"), []byte("node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\nskills: skills\n"+
		"tags:\n  books:\n    skills: [shelve]\n  lights:\n    skills: [lights]\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "profiles", "cc.yaml"), []byte("backend: claude-code\ninstructions: CLAUDE.md\nstartup:\n  command: run\n  ready_pattern: ready\n  ready_timeout: 30s\ntranscript:\n  format: claude-code\n"), 0o600))
	agent := func(tags, user string) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "agents", "a.yaml"), []byte("name: a\nprofile: cc\ntags: ["+tags+"]\nuser: "+user+"\ntranscript:\n  path: /tmp/t\n"), 0o600))
	}
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "agents"), 0o755))
	path := filepath.Join(dir, "pao.yaml")

	agent("books, op", "op")
	assert.NoError(t, ConfigCheckCmd{Path: path}.Run())
	agent("alice, lights", "alice")
	assert.NoError(t, ConfigCheckCmd{Path: path}.Run(), "a user's own source is on the record the node holds, so it may have it")

	require.NoError(t, os.WriteFile(filepath.Join(src, "index.yaml"), []byte("skills: [oops"), 0o600))
	assert.ErrorContains(t, ConfigCheckCmd{Path: path}.Run(), "index.yaml", "the node's source must read as valid, user or not")
	agent("alice", "alice")
	assert.NoError(t, ConfigCheckCmd{Path: path}.Run(), "unless no agent carries a skill")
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
	require.NoError(t, os.WriteFile(path, []byte("node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\nskills: skills\n"+
		"accounts:\n  - name: local\n    metered: false\n"+
		"tags:\n  books:\n    skills: [shelve]\n  lights:\n    skills: [lights]\n"), 0o600))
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

	profile("tags: [lights]\naccount: local\n")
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
	check := func(want string) {
		t.Helper()
		var out strings.Builder
		require.NoError(t, (ConfigCheckCmd{Path: filepath.Join(dir, "pao.yaml")}).run(&out))
		require.Contains(t, out.String(), want)
	}
	base := example("getting-started", "pao.yaml")
	write("pao.yaml", base)
	for _, file := range []string{"profiles/claude-code.yaml", "agents/notes.yaml"} {
		write(file, example("getting-started", file))
	}
	check("1 agent profile(s)")
	write("agents/research.yaml", example("multi-runtime", "agents/research.yaml"))
	write("profiles/codex.yaml", example("multi-runtime", "profiles/codex.yaml"))
	check("2 agent profile(s)")
	write("pao.yaml", base+example("multi-runtime", "subscription accounts in pao.yaml"))
	write("profiles/codex.yaml", "account: work\n"+example("multi-runtime", "profiles/codex.yaml"))
	write("agents/research.yaml", "account: personal\n"+example("multi-runtime", "agents/research.yaml"))
	check("2 agent profile(s)")
	write("agents/research.yaml", example("multi-runtime", "agents/research.yaml"))
	write("pao.yaml", base+example("multi-runtime", "additions to pao.yaml"))
	write("profiles/codex.yaml", example("agents", "profiles/codex.yaml"))
	check("2 agent profile(s)")
}

func TestConfigCheckRefusesAnAgentGivenTwoSecretsForOneVariable(t *testing.T) {
	dir := t.TempDir()
	for _, d := range []string{"profiles", "agents"} {
		require.NoError(t, os.MkdirAll(filepath.Join(dir, d), 0o755))
	}
	path := filepath.Join(dir, "pao.yaml")
	conf := func(secrets string) {
		require.NoError(t, os.WriteFile(path, []byte("node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n"+
			"accounts:\n  - name: local\n    metered: false\nsecrets:\n"+secrets), 0o600))
	}
	token := func(name, tags string) string {
		return "  - name: " + name + "\n    env: PAO_" + strings.ToUpper(strings.ReplaceAll(name, "-", "_")) + "\n    tags: [" + tags + "]\n    inject:\n      hosts: [api.github.com]\n      env: GH_TOKEN\n"
	}
	agent := func(name, tags string) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "agents", name+".yaml"), []byte("name: "+name+"\nprofile: cc\nuser: op\ntags: ["+tags+"]\ntranscript:\n  path: /tmp/t\n"), 0o600))
	}
	check := func() error { return ConfigCheckCmd{Path: path}.run(io.Discard) }
	require.NoError(t, os.WriteFile(filepath.Join(dir, "profiles", "cc.yaml"), []byte("backend: claude-code\nstartup:\n  command: run\n  ready_pattern: ready\n  ready_timeout: 30s\ntranscript:\n  format: claude-code\n"), 0o600))
	conf(token("tok-a", "user-a") + token("tok-b", "user-b"))
	agent("a", "user-a")
	agent("b", "user-b")
	agent("c", "")

	require.NoError(t, check(), "one variable, one secret for each agent")

	agent("c", "user-a, user-b")
	err := check()
	assert.ErrorContains(t, err, `agent "c"`)
	assert.ErrorContains(t, err, "GH_TOKEN")
	agent("c", "")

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
	assert.Contains(t, out, `note: template "t": its tools setting would turn off ToolSearch, which pao's own tools are reached through; pao keeps ToolSearch on`)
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
	assert.Contains(t, out, `note: template "t": its tools setting would turn off ToolSearch`, "the node's default form, as the template is launched with it")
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
  format: harness-jsonl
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
