package recipe

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/stretchr/testify/require"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

const validRecipe = `name: researcher
description: reads and reports
tags: [research]
profile:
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

func writeRecipe(t *testing.T, dir, name, content string) string {
	t.Helper()
	require.NoError(t, os.MkdirAll(dir, 0o700))
	p := filepath.Join(dir, name+".yaml")
	require.NoError(t, os.WriteFile(p, []byte(content), 0o600))
	return p
}

func parse(t *testing.T, content string) (Recipe, error) {
	t.Helper()
	return Parse(writeRecipe(t, t.TempDir(), "researcher", content))
}

func locate(format string, p core.Profile) (string, bool) {
	if format == "harness-jsonl" {
		return filepath.Join(p.Workdir, ".transcripts"), true
	}
	return "", false
}

func TestParseAValidRecipe(t *testing.T) {
	r, err := parse(t, validRecipe)
	require.NoError(t, err)
	assert.Equal(t, "researcher", r.Name)
	assert.Equal(t, []string{"Read", "Grep"}, r.Tools)
	assert.Equal(t, []string{"research"}, r.Tags)
	src := r.Source()
	assert.Equal(t, map[string][]byte{"README.md": []byte("hello")}, src.Files)
	assert.Nil(t, src.Git)
}

func TestInstantiateFillsNameWorkdirAndTranscript(t *testing.T) {
	r, err := parse(t, validRecipe)
	require.NoError(t, err)

	p, err := r.Instantiate("tmp-a", "/srv/pao/temp/tmp-a", locate)
	require.NoError(t, err)

	assert.Equal(t, "tmp-a", p.Name)
	assert.True(t, p.Provisioned)
	assert.False(t, r.Profile.Provisioned)
	assert.Equal(t, "/srv/pao/temp/tmp-a", p.Workdir)
	assert.Equal(t, "/srv/pao/temp/tmp-a/.transcripts", p.Transcript.Path, "an empty transcript path is derived from the workdir by the backend")
	assert.Equal(t, "run-agent --name 'tmp-a' --allow 'Read,Grep' --dir '/srv/pao/temp/tmp-a'", p.Startup.Command)
	assert.Equal(t, r.Tags, p.Tags)
	assert.Empty(t, r.Profile.Name, "the recipe itself is not changed by instantiating it")
}

func TestInstantiateDoesNotShareTagsWithTheRecipe(t *testing.T) {
	r, err := parse(t, validRecipe)
	require.NoError(t, err)
	p, err := r.Instantiate("a", "/w", locate)
	require.NoError(t, err)
	p.Tags[0] = "mutated"
	assert.Equal(t, []string{"research"}, r.Tags)
}

func TestInstantiateCarriesTheInheritListWithoutSharingIt(t *testing.T) {
	r, err := parse(t, strings.Replace(validRecipe, "  backend: claude-code\n", "  backend: claude-code\n  inherit: [settings, memory]\n", 1))
	require.NoError(t, err)
	p, err := r.Instantiate("a", "/w", locate)
	require.NoError(t, err)
	assert.Equal(t, []string{"settings", "memory"}, p.Inherit)
	p.Inherit[0] = "mutated"
	assert.Equal(t, []string{"settings", "memory"}, r.Profile.Inherit)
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
	r, err := parse(t, strings.Replace(validRecipe, `run-agent --name {name} --allow {tools} --dir {workdir}`, `printf '%s|%s|%s' {name} {tools} {workdir}`, 1))
	require.NoError(t, err)
	r.Tools = []string{"Bash(git diff:*)", "x'; touch " + marker + "; '"}

	p, err := r.Instantiate("tmp-a", nasty, locate)
	require.NoError(t, err)

	got := sh(t, p.Startup.Command)
	assert.Equal(t, "tmp-a|Bash(git diff:*),x'; touch "+marker+"; '|"+nasty, got, "every value arrives as a single literal word")
	assert.NoFileExists(t, marker, "nothing in a value is run by the shell")
}

func TestShellVariablesAreLeftAlone(t *testing.T) {
	r, err := parse(t, strings.Replace(validRecipe, `run-agent --name {name} --allow {tools} --dir {workdir}`, `echo ${HOME} ${name} {name}`, 1))
	require.NoError(t, err)
	p, err := r.Instantiate("a", "/w", locate)
	require.NoError(t, err)
	assert.Equal(t, "echo ${HOME} ${name} 'a'", p.Startup.Command, "a shell variable, even one named like a placeholder, is not a placeholder")
}

func TestAdjacentPlaceholdersAreAllSubstituted(t *testing.T) {
	r, err := parse(t, strings.Replace(validRecipe, `run-agent --name {name} --allow {tools} --dir {workdir}`, `x{name}{workdir}{tools}y`, 1))
	require.NoError(t, err)
	p, err := r.Instantiate("a", "/w", locate)
	require.NoError(t, err)
	assert.Equal(t, "x'a''/w''Read,Grep'y", p.Startup.Command)
}

func TestSubstitutionIsSinglePass(t *testing.T) {
	r, err := parse(t, strings.Replace(validRecipe, `run-agent --name {name} --allow {tools} --dir {workdir}`, `echo {tools} {name}`, 1))
	require.NoError(t, err)
	r.Tools = []string{"{name}"}
	p, err := r.Instantiate("a", "/w", locate)
	require.NoError(t, err)
	assert.Equal(t, "echo '{name}' 'a'", p.Startup.Command, "a value that looks like a placeholder is not expanded again")
}

func TestTranscriptPathMayUsePlaceholdersUnquoted(t *testing.T) {
	r, err := parse(t, validRecipe+"transcript:\n  path: \"{workdir}/out-{name}\"\n")
	require.NoError(t, err)
	p, err := r.Instantiate("a", "/w x", nil)
	require.NoError(t, err)
	assert.Equal(t, "/w x/out-a", p.Transcript.Path, "a path is not a shell word, so it is not quoted")
}

func TestNoTranscriptPathAndNoLocatorFailsAtSpawn(t *testing.T) {
	r, err := parse(t, validRecipe)
	require.NoError(t, err, "the recipe is fine; whether a backend can locate its transcript is known at spawn")
	_, err = r.Instantiate("a", "/w", nil)
	require.Error(t, err)
	_, err = r.Instantiate("a", "/w", func(string, core.Profile) (string, bool) { return "", false })
	require.Error(t, err)
	assert.Contains(t, err.Error(), "harness-jsonl")
}

func TestInstantiateHoldsTheProfileToTheUsualRules(t *testing.T) {
	r, err := parse(t, validRecipe)
	require.NoError(t, err)
	_, err = r.Instantiate("Bad Name", "/w", locate)
	assert.Error(t, err, "an invalid agent name")
	r.Profile.Startup.ReadyPattern = "("
	_, err = r.Instantiate("ok", "/w", locate)
	assert.Error(t, err, "an invalid ready pattern")
}

func TestRecipeValidationAtLoad(t *testing.T) {
	cases := map[string]string{
		"bad name":            strings.Replace(validRecipe, "name: researcher", "name: Researcher", 1),
		"name vs file":        strings.Replace(validRecipe, "name: researcher", "name: other", 1),
		"profile name set":    strings.Replace(validRecipe, "  backend: claude-code", "  name: fixed\n  backend: claude-code", 1),
		"profile workdir":     strings.Replace(validRecipe, "  backend: claude-code", "  workdir: /tmp/x\n  backend: claude-code", 1),
		"unknown key":         validRecipe + "extra: 1\n",
		"unknown field":       strings.Replace(validRecipe, "description:", "descr1ption:", 1),
		"unknown placeholder": strings.Replace(validRecipe, "{workdir}", "{workdri}", 1),
		"no backend":          strings.Replace(validRecipe, "  backend: claude-code\n", "", 1),
		"no source":           strings.Replace(validRecipe, "workdir:\n  files:\n    README.md: hello\n", "", 1),
		"two sources":         strings.Replace(validRecipe, "workdir:\n", "workdir:\n  git:\n    url: https://example.com/x.git\n", 1),
		"bad file path":       strings.Replace(validRecipe, "README.md: hello", "../escape: hello", 1),
		"dash git url":        strings.Replace(strings.Replace(validRecipe, "  files:\n    README.md: hello\n", "  git:\n    url: --upload-pack=x\n", 1), "x", "x", 1),
		"empty tool":          strings.Replace(validRecipe, "tools: [Read, Grep]", `tools: ["Read", ""]`, 1),
		"tool with comma":     strings.Replace(validRecipe, "tools: [Read, Grep]", `tools: ["Read,Grep"]`, 1),
		"tool with newline":   strings.Replace(validRecipe, "tools: [Read, Grep]", `tools: ["Read\nGrep"]`, 1),
	}
	for name, content := range cases {
		_, err := parse(t, content)
		assert.Error(t, err, name)
	}
}

func TestEmptyFileSetIsAValidWorkdir(t *testing.T) {
	_, err := parse(t, strings.Replace(validRecipe, "  files:\n    README.md: hello\n", "  files: {}\n", 1))
	require.NoError(t, err)
}

func TestGitSourceIsParsed(t *testing.T) {
	r, err := parse(t, strings.Replace(validRecipe, "  files:\n    README.md: hello\n", "  git:\n    url: https://example.com/x.git\n    ref: v1\n", 1))
	require.NoError(t, err)
	src := r.Source()
	require.NotNil(t, src.Git)
	assert.Equal(t, "https://example.com/x.git", src.Git.URL)
	assert.Equal(t, "v1", src.Git.Ref)
	assert.Nil(t, src.Files)
}

func TestLoadDirFindsLooseRecipesAndSets(t *testing.T) {
	dir := t.TempDir()
	writeRecipe(t, dir, "researcher", validRecipe)
	writeRecipe(t, filepath.Join(dir, "team"), "writer", strings.Replace(validRecipe, "name: researcher", "name: writer", 1))
	writeRecipe(t, filepath.Join(dir, ".hidden"), "ghost", strings.Replace(validRecipe, "name: researcher", "name: ghost", 1))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "team", "sub"), 0o700))
	writeRecipe(t, filepath.Join(dir, "team", "sub"), "deep", strings.Replace(validRecipe, "name: researcher", "name: deep", 1))

	s, err := LoadDir(dir)
	require.NoError(t, err)
	assert.Equal(t, []string{"researcher", "writer"}, s.Names(), "loose, and one level into a set; not hidden dirs, not deeper")
	assert.Equal(t, filepath.Join(dir, "team", "writer.yaml"), s.Path("writer"))
	r, ok := s.Get("writer")
	require.True(t, ok)
	assert.Equal(t, "writer", r.Name)
	_, ok = s.Get("ghost")
	assert.False(t, ok)
}

func TestLoadDirOnAMissingDirIsEmpty(t *testing.T) {
	s, err := LoadDir(filepath.Join(t.TempDir(), "nope"))
	require.NoError(t, err)
	assert.Empty(t, s.Names())
}

func TestABadRecipeIsLeftOutAndTheOthersLoad(t *testing.T) {
	dir := t.TempDir()
	writeRecipe(t, dir, "researcher", validRecipe)
	writeRecipe(t, dir, "broken", "name: broken\n")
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
	writeRecipe(t, dir, "researcher", validRecipe)
	s, err := LoadDir(dir)
	require.NoError(t, err)
	assert.Empty(t, s.Failed())
	assert.NoError(t, s.Err())
}

func TestADuplicateNameAcrossSetsLeavesOutEveryFileOfIt(t *testing.T) {
	dir := t.TempDir()
	writer := strings.Replace(validRecipe, "name: researcher", "name: writer", 1)
	writeRecipe(t, filepath.Join(dir, "a"), "researcher", validRecipe)
	writeRecipe(t, filepath.Join(dir, "b"), "researcher", validRecipe)
	writeRecipe(t, filepath.Join(dir, "c"), "researcher", validRecipe)
	writeRecipe(t, filepath.Join(dir, "c"), "writer", writer)
	s, err := LoadDir(dir)
	require.NoError(t, err)
	assert.Equal(t, []string{"writer"}, s.Names(), "neither copy of an ambiguous name is picked")
	var paths []string
	for _, f := range s.Failed() {
		paths = append(paths, f.Path)
		assert.Contains(t, f.Err.Error(), "defined in")
	}
	assert.ElementsMatch(t, []string{
		filepath.Join(dir, "a", "researcher.yaml"),
		filepath.Join(dir, "b", "researcher.yaml"),
		filepath.Join(dir, "c", "researcher.yaml"),
	}, paths)
}

func TestDropLeavesOutTheRecipesACheckRefuses(t *testing.T) {
	dir := t.TempDir()
	writeRecipe(t, dir, "researcher", validRecipe)
	writer := strings.Replace(validRecipe, "name: researcher", "name: writer", 1)
	writeRecipe(t, dir, "writer", strings.Replace(writer, "tags: [research]", "tags: [write]", 1))
	s, err := LoadDir(dir)
	require.NoError(t, err)
	s.Drop(func(p core.Profile) error {
		if slices.Contains(p.Tags, "write") {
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

func TestInstantiateDoesNotShareLevelsWithTheRecipe(t *testing.T) {
	r, err := parse(t, strings.Replace(validRecipe, "tags: [research]\n", "tags: [research]\nlevels:\n  message: 2\n", 1))
	require.NoError(t, err)
	p, err := r.Instantiate("a", "/w", locate)
	require.NoError(t, err)
	for k := range p.Levels {
		p.Levels[k] = 9
	}
	for _, v := range r.Profile.Levels {
		assert.NotEqual(t, 9, v)
	}
}

func TestAnOldRecipeIsRefusedWithThePointerToMigrate(t *testing.T) {
	old := strings.Replace(validRecipe, "tags: [research]\nprofile:\n  backend: claude-code\n", "profile:\n  backend: claude-code\n  tags: [research]\n", 1)
	_, err := parse(t, old)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "profile:")
	assert.Contains(t, err.Error(), "tags")
	assert.Contains(t, err.Error(), "pao config migrate")
	for _, field := range []string{"  name: x\n", "  workdir: /w\n", "  user: alice\n"} {
		_, err := parse(t, strings.Replace(validRecipe, "  backend: claude-code\n", "  backend: claude-code\n"+field, 1))
		assert.Error(t, err, field)
	}
}

func TestASpawnTakesTheRecipesOwnSettingsOverItsTemplate(t *testing.T) {
	r, err := parse(t, validRecipe+"levels:\n  message: 2\nbudget:\n  floor: 7\nmessage_prefix: channel\ntranscript:\n  path: \"{workdir}/{name}.jsonl\"\n")
	require.NoError(t, err)
	r.Profile.Account = "tmpl"
	p, err := r.Instantiate("a", "/w", locate)
	require.NoError(t, err)
	assert.Equal(t, []string{"research"}, p.Tags)
	assert.Equal(t, 2, p.Levels["message"])
	assert.InDelta(t, 7.0, p.Budget.Floor, 0)
	assert.EqualValues(t, core.PrefixChannel, p.MessagePrefix)
	assert.Equal(t, "/w/a.jsonl", p.Transcript.Path, "the path's placeholders are filled")
	assert.Equal(t, "tmpl", p.Account, "the template's account, with none on the recipe")
	r.Account = "own"
	p, err = r.Instantiate("a", "/w", locate)
	require.NoError(t, err)
	assert.Equal(t, "own", p.Account)
	p.Tags[0] = "changed"
	assert.Equal(t, []string{"research"}, r.Tags, "a spawn shares nothing with the recipe")

	_, err = parse(t, validRecipe+"transcript:\n  path: \"{nope}\"\n")
	assert.ErrorContains(t, err, "unknown placeholder {nope}")
}

const compactRecipe = `name: researcher
tags: [research]
profile:
  backend: claude-code
  startup:
    command: "run-agent --dir {workdir}"
    ready_pattern: "READY>"
    ready_timeout: 30s
  transcript:
    format: claude-code
  %s
workdir:
  files:
    README.md: hello
transcript:
  path: /t/{name}
compact_policy:
  ok: 60
  must: 85
  prep: write your notes
`

func TestARecipeCarriesACompactPolicyForItsSpawns(t *testing.T) {
	how := "compact:\n    reader: claude-code\n    window: 200000\n    command: /compact"
	r, err := parse(t, strings.Replace(compactRecipe, "%s", how, 1))
	require.NoError(t, err)
	p, err := r.Instantiate("r-1", "/w", nil)
	require.NoError(t, err)
	assert.Equal(t, core.CompactPolicy{OK: 60, Must: 85, Prep: "write your notes"}, p.CompactPolicy)
	assert.Equal(t, 200000, p.Compact.Window)

	_, err = parse(t, strings.Replace(compactRecipe, "%s", "", 1))
	assert.ErrorContains(t, err, "the template cannot be compacted", "refused when the recipe is accepted")
}

func TestARecipesInstructionsFileIsInsideItsWorkdir(t *testing.T) {
	r, err := parse(t, strings.Replace(validRecipe, "  backend: claude-code\n", "  backend: claude-code\n  instructions: CLAUDE.md\n", 1))
	require.NoError(t, err)
	assert.Equal(t, "CLAUDE.md", r.Profile.Instructions)
	_, err = parse(t, strings.Replace(validRecipe, "  backend: claude-code\n", "  backend: claude-code\n  instructions: ../CLAUDE.md\n", 1))
	assert.ErrorContains(t, err, "must be a file inside the working directory")
}

func TestCodexRecipeRequiresOperatorOwnedWorkdir(t *testing.T) {
	_, err := parse(t, `name: researcher
tags: [research]
profile:
  backend: codex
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
	require.ErrorContains(t, err, "codex requires an operator-owned workdir")
}

func TestInstantiateDoesNotShareToolLists(t *testing.T) {
	for _, form := range []string{"keep", "disable"} {
		t.Run(form, func(t *testing.T) {
			spec := strings.Replace(validRecipe, "profile:\n", "profile:\n  tools:\n    "+form+": [Read]\n", 1)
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
