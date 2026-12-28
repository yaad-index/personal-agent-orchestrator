package launch

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"

	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/stretchr/testify/require"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

const validLaunchYAML = `description: reads and reports
backend: claude-code
startup:
  command: "run-agent --name {name} --allow {tools} --dir {workdir}"
  ready_pattern: "READY>"
  ready_timeout: 30s
transcript:
  format: harness-jsonl
workdir:
  files:
    README.md: hello
tools: [Read, Grep]
`

func writeLaunchYAML(t *testing.T, dir, name, content string) string {
	t.Helper()
	require.NoError(t, os.MkdirAll(dir, 0o700))
	p := filepath.Join(dir, name+".yaml")
	require.NoError(t, os.WriteFile(p, []byte(content), 0o600))
	return p
}

func parse(t *testing.T, content string) (Definition, error) {
	t.Helper()
	return Parse(writeLaunchYAML(t, t.TempDir(), "researcher", content))
}

func locate(format string, p core.Profile) (string, bool) {
	if format == "harness-jsonl" {
		return filepath.Join(p.Workdir, ".transcripts"), true
	}
	return "", false
}

func TestParseAValidProfile(t *testing.T) {
	r, err := parse(t, validLaunchYAML)
	require.NoError(t, err)
	assert.Equal(t, "researcher", r.Name)
	assert.Equal(t, []string{"Read", "Grep"}, r.LaunchTools)
	assert.Empty(t, r.Tags)
	src := r.Source()
	assert.Equal(t, map[string][]byte{"README.md": []byte("hello")}, src.Files)
	assert.Nil(t, src.Git)
}

func TestInstantiateFillsNameWorkdirAndTranscript(t *testing.T) {
	r, err := parse(t, validLaunchYAML)
	require.NoError(t, err)

	p, err := r.Instantiate("tmp-a", "/srv/pao/temp/tmp-a", locate)
	require.NoError(t, err)

	assert.Equal(t, "tmp-a", p.Name)
	assert.True(t, p.Provisioned)
	assert.False(t, r.Provisioned)
	assert.Equal(t, "/srv/pao/temp/tmp-a", p.Workdir)
	assert.Equal(t, "/srv/pao/temp/tmp-a/.transcripts", p.Transcript.Path, "an empty transcript path is derived from the workdir by the backend")
	assert.Equal(t, "run-agent --name 'tmp-a' --allow 'Read,Grep' --dir '/srv/pao/temp/tmp-a'", p.Startup.Command)
	assert.Equal(t, r.Tags, p.Tags)
	assert.Empty(t, r.Profile.Name, "the profile itself is not changed by instantiating it")
}

func TestNoSourceProducesAnEmptyDirectory(t *testing.T) {
	r, err := parse(t, strings.Split(validLaunchYAML, "workdir:")[0])
	require.NoError(t, err)
	assert.NotNil(t, r.Source().Files)
	assert.Empty(t, r.Source().Files)
}

func TestInstantiateCarriesTheInheritListWithoutSharingIt(t *testing.T) {
	r, err := parse(t, strings.Replace(validLaunchYAML, "backend: claude-code\n", "backend: claude-code\ninherit: [settings, memory]\n", 1))
	require.NoError(t, err)
	p, err := r.Instantiate("a", "/w", locate)
	require.NoError(t, err)
	assert.Equal(t, []string{"settings", "memory"}, p.Inherit)
	p.Inherit[0] = "mutated"
	assert.Equal(t, []string{"settings", "memory"}, r.Inherit)
}

func sh(t *testing.T, command string) string {
	t.Helper()
	out, err := exec.Command("sh", "-c", command).Output()
	require.NoError(t, err)
	return string(out)
}

func TestSubstitutedValuesReachTheShellAsOneLiteralWord(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "pwned")
	nasty := "it's a dir; touch " + marker + " #"
	r, err := parse(t, strings.Replace(validLaunchYAML, `run-agent --name {name} --allow {tools} --dir {workdir}`, `printf '%s|%s|%s' {name} {tools} {workdir}`, 1))
	require.NoError(t, err)
	r.LaunchTools = []string{"Bash(git diff:*)", "x'; touch " + marker + "; '"}

	p, err := r.Instantiate("tmp-a", nasty, locate)
	require.NoError(t, err)

	got := sh(t, p.Startup.Command)
	assert.Equal(t, "tmp-a|Bash(git diff:*),x'; touch "+marker+"; '|"+nasty, got, "every value arrives as a single literal word")
	assert.NoFileExists(t, marker, "nothing in a value is run by the shell")
}

func TestShellVariablesAreLeftAlone(t *testing.T) {
	r, err := parse(t, strings.Replace(validLaunchYAML, `run-agent --name {name} --allow {tools} --dir {workdir}`, `echo ${HOME} ${name} {name}`, 1))
	require.NoError(t, err)
	p, err := r.Instantiate("a", "/w", locate)
	require.NoError(t, err)
	assert.Equal(t, "echo ${HOME} ${name} 'a'", p.Startup.Command, "a shell variable, even one named like a placeholder, is not a placeholder")
}

func TestAdjacentPlaceholdersAreAllSubstituted(t *testing.T) {
	r, err := parse(t, strings.Replace(validLaunchYAML, `run-agent --name {name} --allow {tools} --dir {workdir}`, `x{name}{workdir}{tools}y`, 1))
	require.NoError(t, err)
	p, err := r.Instantiate("a", "/w", locate)
	require.NoError(t, err)
	assert.Equal(t, "x'a''/w''Read,Grep'y", p.Startup.Command)
}

func TestSubstitutionIsSinglePass(t *testing.T) {
	r, err := parse(t, strings.Replace(validLaunchYAML, `run-agent --name {name} --allow {tools} --dir {workdir}`, `echo {tools} {name}`, 1))
	require.NoError(t, err)
	r.LaunchTools = []string{"{name}"}
	p, err := r.Instantiate("a", "/w", locate)
	require.NoError(t, err)
	assert.Equal(t, "echo '{name}' 'a'", p.Startup.Command, "a value that looks like a placeholder is not expanded again")
}

func TestTranscriptPathMayUsePlaceholdersUnquoted(t *testing.T) {
	r, err := parse(t, strings.Replace(validLaunchYAML, "transcript:\n", "transcript:\n  path: \"{workdir}/out-{name}\"\n", 1))
	require.NoError(t, err)
	p, err := r.Instantiate("a", "/w x", nil)
	require.NoError(t, err)
	assert.Equal(t, "/w x/out-a", p.Transcript.Path, "a path is not a shell word, so it is not quoted")
}

func TestNoTranscriptPathAndNoLocatorFailsAtSpawn(t *testing.T) {
	r, err := parse(t, validLaunchYAML)
	require.NoError(t, err, "the profile is fine; whether a backend can locate its transcript is known at spawn")
	_, err = r.Instantiate("a", "/w", nil)
	require.Error(t, err)
	_, err = r.Instantiate("a", "/w", func(string, core.Profile) (string, bool) { return "", false })
	require.Error(t, err)
	assert.Contains(t, err.Error(), "harness-jsonl")
}

func TestInstantiateHoldsTheProfileToTheUsualRules(t *testing.T) {
	r, err := parse(t, validLaunchYAML)
	require.NoError(t, err)
	_, err = r.Instantiate("Bad Name", "/w", locate)
	assert.Error(t, err, "an invalid agent name")
	r.Startup.ReadyPattern = "("
	_, err = r.Instantiate("ok", "/w", locate)
	assert.Error(t, err, "an invalid ready pattern")
}

func TestLaunchProfileValidationAtLoad(t *testing.T) {
	cases := map[string]string{
		"profile name set":    strings.Replace(validLaunchYAML, "backend: claude-code", "name: fixed\nbackend: claude-code", 1),
		"profile workdir":     strings.Replace(validLaunchYAML, "backend: claude-code", "workdir: /tmp/x\nbackend: claude-code", 1),
		"unknown key":         validLaunchYAML + "extra: 1\n",
		"unknown field":       strings.Replace(validLaunchYAML, "description:", "descr1ption:", 1),
		"unknown placeholder": strings.Replace(validLaunchYAML, "{workdir}", "{workdri}", 1),
		"no backend":          strings.Replace(validLaunchYAML, "backend: claude-code\n", "", 1),
		"two sources":         strings.Replace(validLaunchYAML, "workdir:\n", "workdir:\n  git:\n    url: https://example.com/x.git\n", 1),
		"bad file path":       strings.Replace(validLaunchYAML, "README.md: hello", "../escape: hello", 1),
		"dash git url":        strings.Replace(strings.Replace(validLaunchYAML, "  files:\n    README.md: hello\n", "  git:\n    url: --upload-pack=x\n", 1), "x", "x", 1),
		"empty tool":          strings.Replace(validLaunchYAML, "tools: [Read, Grep]", `tools: ["Read", ""]`, 1),
		"tool with comma":     strings.Replace(validLaunchYAML, "tools: [Read, Grep]", `tools: ["Read,Grep"]`, 1),
		"tool with newline":   strings.Replace(validLaunchYAML, "tools: [Read, Grep]", `tools: ["Read\nGrep"]`, 1),
	}
	for name, content := range cases {
		_, err := parse(t, content)
		assert.Error(t, err, name)
	}
}

func TestEmptyFileSetIsAValidWorkdir(t *testing.T) {
	_, err := parse(t, strings.Replace(validLaunchYAML, "  files:\n    README.md: hello\n", "  files: {}\n", 1))
	require.NoError(t, err)
}

func TestGitSourceIsParsed(t *testing.T) {
	r, err := parse(t, strings.Replace(validLaunchYAML, "  files:\n    README.md: hello\n", "  git:\n    url: https://example.com/x.git\n    ref: v1\n", 1))
	require.NoError(t, err)
	src := r.Source()
	require.NotNil(t, src.Git)
	assert.Equal(t, "https://example.com/x.git", src.Git.URL)
	assert.Equal(t, "v1", src.Git.Ref)
	assert.Nil(t, src.Files)
}

func TestLoadDirOnAMissingDirIsEmpty(t *testing.T) {
	s, err := LoadDir(filepath.Join(t.TempDir(), "nope"))
	require.NoError(t, err)
	assert.Empty(t, s.Names())
}

func TestABadLaunchProfileIsLeftOutAndTheOthersLoad(t *testing.T) {
	dir := t.TempDir()
	writeLaunchYAML(t, dir, "researcher", validLaunchYAML)
	writeLaunchYAML(t, dir, "broken", "name: broken\n")
	s, err := LoadDir(dir)
	require.NoError(t, err)
	assert.Equal(t, []string{"researcher"}, s.Names())
	f := s.Failed()
	require.Len(t, f, 1)
	assert.Equal(t, filepath.Join(dir, "broken.yaml"), f[0].Path)
	require.Error(t, s.Err())
	assert.Contains(t, s.Err().Error(), "broken.yaml")
}

func TestALoadWithNothingLeftOutHasNoError(t *testing.T) {
	dir := t.TempDir()
	writeLaunchYAML(t, dir, "researcher", validLaunchYAML)
	s, err := LoadDir(dir)
	require.NoError(t, err)
	assert.Empty(t, s.Failed())
	assert.NoError(t, s.Err())
}

func TestDropLeavesOutTheLaunchProfilesACheckRefuses(t *testing.T) {
	dir := t.TempDir()
	writeLaunchYAML(t, dir, "researcher", validLaunchYAML)
	writer := strings.Replace(validLaunchYAML, "name: researcher", "name: writer", 1)
	writeLaunchYAML(t, dir, "writer", strings.Replace(writer, "tags: [research]", "tags: [write]", 1))
	s, err := LoadDir(dir)
	require.NoError(t, err)
	s.Drop(func(p core.Profile) error {
		if p.TemplateName == "writer" {
			return errors.New("cannot run here")
		}
		return nil
	})
	assert.Equal(t, []string{"researcher"}, s.Names())
	_, ok := s.Get("writer")
	assert.False(t, ok)
	assert.Empty(t, s.Path("writer"))
	f := s.Failed()
	require.Len(t, f, 1)
	assert.Equal(t, filepath.Join(dir, "writer.yaml"), f[0].Path)
	assert.Equal(t, filepath.Join(dir, "writer.yaml")+": cannot run here", f[0].Err.Error())
}

func TestInstantiateDoesNotShareLevelsWithTheLaunchProfile(t *testing.T) {
	r, err := parse(t, strings.Replace(validLaunchYAML, "description:", "levels:\n  message: 2\ndescription:", 1))
	require.NoError(t, err)
	p, err := r.Instantiate("a", "/w", locate)
	require.NoError(t, err)
	for k := range p.Levels {
		p.Levels[k] = 9
	}
	for _, v := range r.Levels {
		assert.NotEqual(t, 9, v)
	}
}

func TestLaunchProfileCannotSupplyTagsOrNestAnotherProfile(t *testing.T) {
	for _, field := range []string{"tags: [extra]", "profile: other", "name: other"} {
		_, err := parse(t, validLaunchYAML+field+"\n")
		require.Error(t, err)
	}
}

func TestLaunchSettings(t *testing.T) {
	r, err := parse(t, strings.Replace(validLaunchYAML, "format: harness-jsonl", "format: harness-jsonl\n  path: '{workdir}/{name}.jsonl'", 1)+"levels:\n  message: 2\nbudget:\n  floor: 7\nmessage_prefix: channel\naccount: own\n")
	require.NoError(t, err)
	p, err := r.Instantiate("a", "/w", locate)
	require.NoError(t, err)
	assert.Empty(t, p.Tags)
	assert.Equal(t, 2, p.Levels["message"])
	assert.InDelta(t, 7.0, p.Budget.Floor, 0)
	assert.EqualValues(t, core.PrefixChannel, p.MessagePrefix)
	assert.Equal(t, "/w/a.jsonl", p.Transcript.Path)
	assert.Equal(t, "own", p.Account)
}

const compactLaunchProfile = `backend: claude-code
startup:
  command: "run-agent --dir {workdir}"
  ready_pattern: "READY>"
  ready_timeout: 30s
transcript:
  path: /t/{name}
  format: claude-code
%s
workdir:
  files:
    README.md: hello
compact_policy:
  ok: 60
  must: 85
  prep: write your notes
`

func TestALaunchProfileCarriesACompactPolicyForItsSpawns(t *testing.T) {
	how := "compact:\n    reader: claude-code\n    window: 200000\n    command: /compact"
	r, err := parse(t, strings.Replace(compactLaunchProfile, "%s", how, 1))
	require.NoError(t, err)
	p, err := r.Instantiate("r-1", "/w", nil)
	require.NoError(t, err)
	assert.Equal(t, core.CompactPolicy{OK: 60, Must: 85, Prep: "write your notes"}, p.CompactPolicy)
	assert.Equal(t, 200000, p.Compact.Window)

	_, err = parse(t, strings.Replace(compactLaunchProfile, "%s", "", 1))
	assert.ErrorContains(t, err, "the template cannot be compacted", "refused when the profile is accepted")
}

func TestALaunchProfilesInstructionsFileIsInsideItsWorkdir(t *testing.T) {
	r, err := parse(t, strings.Replace(validLaunchYAML, "backend: claude-code\n", "backend: claude-code\ninstructions: CLAUDE.md\n", 1))
	require.NoError(t, err)
	assert.Equal(t, "CLAUDE.md", r.Instructions)
	_, err = parse(t, strings.Replace(validLaunchYAML, "backend: claude-code\n", "backend: claude-code\ninstructions: ../CLAUDE.md\n", 1))
	assert.ErrorContains(t, err, "must be a file inside the working directory")
}

func TestCodexLaunchProfileRequiresExplicitLogin(t *testing.T) {
	_, err := parse(t, `backend: codex
inherit: [instructions, mcp, skills, settings]
startup:
  command: codex -c forced_login_method=chatgpt
  ready_pattern: 'for shortcuts'
  ready_timeout: 120s
transcript:
  format: codex
workdir:
  files:
    README.md: hello
`)
	require.ErrorContains(t, err, "codex profiles require share_login")
}

func TestInstantiateDoesNotShareToolLists(t *testing.T) {
	for _, form := range []string{"keep", "disable"} {
		t.Run(form, func(t *testing.T) {
			spec := strings.Replace(validLaunchYAML, "tools: [Read, Grep]\n", "tools:\n  "+form+": [Read]\n", 1)
			r, err := parse(t, spec)
			require.NoError(t, err)
			a, err := r.Instantiate("a", "/a", locate)
			require.NoError(t, err)
			b, err := r.Instantiate("b", "/b", locate)
			require.NoError(t, err)
			list := func(p core.Profile) []string {
				if form == "keep" {
					tools, ok := p.KeptTools()
					require.True(t, ok)
					return tools
				}
				return p.DisabledTools()
			}
			require.Equal(t, []string{"Read"}, list(a))
			list(a)[0] = "Bash"
			assert.Equal(t, []string{"Read"}, list(r.Profile))
			assert.Equal(t, []string{"Read"}, list(b))
		})
	}
}

func TestTagsAddToTheLaunchToolsEachOnce(t *testing.T) {
	r, err := parse(t, validLaunchYAML)
	require.NoError(t, err)
	p, err := r.InstantiateWith("a", "/w", locate, Extra{Tools: []string{"Glob", "Read", "Glob"}})
	require.NoError(t, err)
	assert.Contains(t, p.Startup.Command, "--allow 'Read,Grep,Glob'")
	assert.Equal(t, []string{"Read", "Grep"}, r.LaunchTools, "the profile is not changed for the next launch")
	again, err := r.Instantiate("b", "/w", locate)
	require.NoError(t, err)
	assert.Contains(t, again.Startup.Command, "--allow 'Read,Grep'")
}

func TestATagsSandboxNeedsABackendWithOne(t *testing.T) {
	r, err := parse(t, validLaunchYAML)
	require.NoError(t, err)
	_, err = r.InstantiateWith("a", "/w", locate, Extra{Sandbox: "read-only"})
	assert.ErrorContains(t, err, "has no sandbox mode for a tag to set")
}

func codexLocate(_ string, p core.Profile) (string, bool) {
	return filepath.Join(p.Workdir, ".t"), true
}

func TestATagsSandboxReplacesTheStartupCommandsOnACodexProfile(t *testing.T) {
	const profile = `account: personal
share_login: true
backend: codex
inherit: [instructions, mcp, skills, settings]
instructions: AGENTS.md
startup:
  command: codex -c forced_login_method=chatgpt
  ready_pattern: 'for shortcuts'
  ready_timeout: 120s
transcript:
  format: codex
workdir:
  git:
    url: https://example.com/<owner>/<repo>.git
    dir: repo
`
	r, err := parse(t, profile)
	require.NoError(t, err)
	p, err := r.InstantiateWith("a", "/w", codexLocate, Extra{Sandbox: "read-only"})
	require.NoError(t, err)
	assert.Equal(t, "codex -c forced_login_method=chatgpt --sandbox read-only --enable shell_tool", p.Startup.Command)
	p, err = r.InstantiateWith("b", "/w", codexLocate, Extra{})
	require.NoError(t, err)
	assert.Equal(t, "codex -c forced_login_method=chatgpt", p.Startup.Command, "no tag, the profile's own")
	_, err = r.InstantiateWith("c", "/w", codexLocate, Extra{Sandbox: "bogus"})
	assert.ErrorContains(t, err, "no sandbox mode")
	p, err = r.InstantiateWith("d", "/w", codexLocate, Extra{Sandbox: "workspace-write"})
	require.NoError(t, err)
	assert.Equal(t, "codex -c forced_login_method=chatgpt --sandbox workspace-write --enable shell_tool", p.Startup.Command)

	const command = "codex -c forced_login_method=chatgpt"
	const edit = command + " --sandbox workspace-write"
	r, err = parse(t, strings.Replace(profile, command, edit, 1))
	require.NoError(t, err)
	p, err = r.Instantiate("e", "/w", codexLocate)
	require.NoError(t, err)
	assert.Equal(t, edit, p.Startup.Command)
	assert.True(t, p.ProvisionedLogin)

	_, err = parse(t, strings.Replace(profile, command, command+" --enable memories --sandbox workspace-write", 1))
	assert.ErrorContains(t, err, "without memories")
}
