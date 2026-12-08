package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// skillSource is a source holding the named skills, each in its own file.
func skillSource(t *testing.T, names ...string) string {
	t.Helper()
	dir := t.TempDir()
	index := "skills:\n"
	for _, n := range names {
		writeRaw(t, filepath.Join(dir, n+".md"), "# "+n+"\n")
		index += "  - {name: " + n + ", file: " + n + ".md, description: about " + n + "}\n"
	}
	writeRaw(t, filepath.Join(dir, "index.yaml"), index)
	return dir
}

// skillsNode is a node whose tag "lights" carries the skill "lights" and
// whose tag "books" carries "shelve" and "lights", with a template that names
// an instructions file ("cc") and one that does not ("plain").
func skillsNode(t *testing.T, global string) (dir, path string) {
	t.Helper()
	dir = t.TempDir()
	path = filepath.Join(dir, "pao.yaml")
	conf := "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n" +
		"tags:\n  lights:\n    skills: [lights]\n  books:\n    skills: [shelve, lights]\n"
	if global != "" {
		conf += "skills: " + global + "\n"
	}
	writeRaw(t, path, conf)
	writeRaw(t, filepath.Join(dir, "profiles", "cc.yaml"), compactable+"instructions: CLAUDE.md\n")
	writeRaw(t, filepath.Join(dir, "profiles", "plain.yaml"), compactable)
	return dir, path
}

func TestATemplateNamesItsInstructionsFileInsideTheWorkdir(t *testing.T) {
	p, err := ParseTemplate([]byte(compactable + "instructions: CLAUDE.md\n"))
	require.NoError(t, err)
	assert.Equal(t, "CLAUDE.md", p.Instructions)
	p, err = ParseTemplate([]byte(compactable + "instructions: docs/AGENTS.md\n"))
	require.NoError(t, err)
	assert.Equal(t, "docs/AGENTS.md", p.Instructions)
	for _, bad := range []string{"/etc/motd", "../CLAUDE.md", "a/../../b", `'a\b.md'`} {
		_, err := ParseTemplate([]byte(compactable + "instructions: " + bad + "\n"))
		assert.ErrorContains(t, err, "must be a file inside the working directory", bad)
	}
	_, err = ParseInstance([]byte("name: a\nprofile: cc\ninstructions: CLAUDE.md\n"))
	assert.Error(t, err, "the instructions file is the template's, not the agent's")
}

func TestATagNamesItsSkills(t *testing.T) {
	_, path := skillsNode(t, "")
	cfg, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, []string{"shelve", "lights"}, cfg.Orchestrator.Tags["books"].Skills)
	assert.Equal(t, []string{"lights", "shelve"}, cfg.Orchestrator.SkillsOf([]string{"lights", "books", "none"}), "once each, by name")
	assert.Empty(t, cfg.Orchestrator.SkillsOf([]string{"none"}))

	for why, tag := range map[string]string{
		"a capital":  "skills: [Lights]",
		"a space":    "skills: ['a b']",
		"too long":   "skills: [" + strings.Repeat("a", 65) + "]",
		"twice":      "skills: [lights, lights]",
		"an unknown": "skillz: [lights]",
	} {
		writeRaw(t, path, "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\ntags:\n  t:\n    "+tag+"\n")
		_, err := Load(path)
		assert.Error(t, err, why)
	}
}

func TestTheNodesSourceIsResolvedAgainstTheConfig(t *testing.T) {
	dir, path := skillsNode(t, "skills")
	cfg, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(dir, "skills"), cfg.Orchestrator.Skills)

	abs := t.TempDir()
	_, path = skillsNode(t, abs)
	cfg, err = Load(path)
	require.NoError(t, err)
	assert.Equal(t, abs, cfg.Orchestrator.Skills)
}

func TestAnAgentWithSkillsNeedsATemplateThatNamesAnInstructionsFile(t *testing.T) {
	dir, path := skillsNode(t, "")
	writeRaw(t, filepath.Join(dir, "agents", "a.yaml"), "name: a\nprofile: cc\ntags: [lights]\ntranscript:\n  path: /t/a\n")
	writeRaw(t, filepath.Join(dir, "agents", "b.yaml"), "name: b\nprofile: plain\ntags: [none]\ntranscript:\n  path: /t/b\n")
	_, err := Load(path)
	require.NoError(t, err, "no skills on a plain template is fine")

	writeRaw(t, filepath.Join(dir, "agents", "b.yaml"), "name: b\nprofile: plain\ntags: [books]\ntranscript:\n  path: /t/b\n")
	_, err = Load(path)
	assert.ErrorContains(t, err, "its tags carry skills (lights, shelve), but its template names no instructions file", "refused at load")

	templates, err := LoadTemplates(filepath.Join(dir, "profiles"))
	require.NoError(t, err)
	o := Orchestrator{Tags: map[string]Bundle{"books": {Skills: []string{"shelve"}}}}
	_, err = ParseAgent([]byte("name: c\nprofile: plain\ntags: [books]\ntranscript:\n  path: /t/c\n"), templates, o)
	assert.ErrorContains(t, err, "names no instructions file", "refused as an agent saved from the UI is checked")
	_, err = ParseAgent([]byte("name: c\nprofile: cc\nuser: op\ntags: [books]\ntranscript:\n  path: /t/c\n"), templates, o)
	assert.NoError(t, err)
}

func TestASkillIsLookedUpInTheUsersSourceThenTheNodes(t *testing.T) {
	user := skillSource(t, "lights")
	global := skillSource(t, "shelve", "lights")
	o := Orchestrator{Skills: global, Tags: map[string]Bundle{"books": {Skills: []string{"shelve", "lights"}}, "garden": {Skills: []string{"water"}}}}
	books := core.Profile{Name: "a", Tags: []string{"books"}}

	assert.NoError(t, o.CheckSkillNames(books, user), "lights in the user's, shelve falls back to the node's")
	assert.NoError(t, o.CheckSkillNames(books, ""), "no user's source: the node's alone")
	assert.NoError(t, o.CheckSkillNames(core.Profile{Name: "a", Tags: []string{"none"}}, ""), "no skills, nothing to look up")

	err := o.CheckSkillNames(core.Profile{Name: "a", Tags: []string{"garden"}}, user)
	assert.ErrorContains(t, err, `skill "water", which is in no skills source it looks in (its user's `+user+`, then the node's `+global+`)`)

	onlyUser := Orchestrator{Tags: o.Tags}
	assert.NoError(t, Orchestrator{Tags: o.Tags}.CheckSkillNames(core.Profile{Name: "a", Tags: []string{"books"}}, skillSource(t, "shelve", "lights")), "a user's source alone")
	assert.ErrorContains(t, onlyUser.CheckSkillNames(books, user), `skill "shelve", which is in no skills source it looks in (its user's `+user+`)`)
	assert.ErrorContains(t, onlyUser.CheckSkillNames(books, ""), "none: neither its user nor the node keeps one")

	problems := Orchestrator{Skills: skillSource(t), Tags: o.Tags}.SkillProblems(books, "")
	assert.Len(t, problems, 2, "each missing skill, not only the first")
}

func TestABrokenIndexMeansTheNamesCannotBeChecked(t *testing.T) {
	user := skillSource(t, "lights")
	global := skillSource(t, "shelve", "lights")
	o := Orchestrator{Skills: global, Tags: map[string]Bundle{"books": {Skills: []string{"shelve"}}}}
	books := core.Profile{Name: "a", Tags: []string{"books"}}

	require.NoError(t, os.WriteFile(filepath.Join(user, "index.yaml"), []byte("skills: [oops"), 0o600))
	problems := o.SkillProblems(books, user)
	require.Len(t, problems, 1, "the broken index, and no missing name it cannot know")
	assert.ErrorContains(t, problems[0], user)
	assert.Error(t, o.CheckSkillNames(books, user), "though shelve is in the node's: the user's might override it")

	assert.NoError(t, o.CheckSkillNames(core.Profile{Name: "a", Tags: []string{"none"}}, user), "an agent with no skills reads no index")

	require.NoError(t, os.Remove(filepath.Join(global, "index.yaml")))
	problems = o.SkillProblems(books, "")
	require.Len(t, problems, 1)
	assert.True(t, errors.Is(problems[0], os.ErrNotExist))
}
