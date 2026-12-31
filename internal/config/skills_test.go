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
	p, err := DecodeProfileFields([]byte(compactable + "instructions: CLAUDE.md\n"))
	require.NoError(t, err)
	assert.Equal(t, "CLAUDE.md", p.Instructions)
	p, err = DecodeProfileFields([]byte(compactable + "instructions: docs/AGENTS.md\n"))
	require.NoError(t, err)
	assert.Equal(t, "docs/AGENTS.md", p.Instructions)
	for _, bad := range []string{"/etc/motd", "../CLAUDE.md", "a/../../b", `'a\b.md'`} {
		_, err := DecodeProfileFields([]byte(compactable + "instructions: " + bad + "\n"))
		assert.ErrorContains(t, err, "must be a file inside the working directory", bad)
	}
}

func TestATagNamesItsSkills(t *testing.T) {
	_, path := skillsNode(t, skillSource(t, "lights", "shelve"))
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
	require.NoError(t, os.Rename(skillSource(t, "lights", "shelve"), filepath.Join(dir, "skills")))
	cfg, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(dir, "skills"), cfg.Orchestrator.Skills)

	abs := skillSource(t, "lights", "shelve")
	_, path = skillsNode(t, abs)
	cfg, err = Load(path)
	require.NoError(t, err)
	assert.Equal(t, abs, cfg.Orchestrator.Skills)
}

func TestAnAgentWithSkillsNeedsATemplateThatNamesAnInstructionsFile(t *testing.T) {
	o := Orchestrator{Tags: map[string]Bundle{"books": {Skills: []string{"shelve", "lights"}}}}
	agent := func(tags, extra string) error {
		_, err := ParseProfile([]byte("name: c\ntags: ["+tags+"]\n"+compactable+"  path: /t/c\n"+extra), o)
		return err
	}
	require.NoError(t, agent("none", ""), "no skills on a plain template is fine")
	assert.ErrorContains(t, agent("books", ""), "its tags carry skills (lights, shelve), but its profile names no instructions file", "refused as the node checks the profile an agent starts from")
	assert.NoError(t, agent("books", "instructions: CLAUDE.md\n"))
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

func TestSnapshotChecksEverySkillAndTag(t *testing.T) {
	dir, path := skillsNode(t, "")
	_, err := Load(path)
	require.ErrorContains(t, err, "unknown skill")
	src := filepath.Join(dir, "skills")
	require.NoError(t, os.Rename(skillSource(t, "lights", "shelve"), src))
	cfg, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, src, cfg.Orchestrator.Skills)
	for _, index := range []string{"skills: [", "skills: []", "skills: [{name: extra, description: d, file: missing}]", "skills: [{name: extra, description: d, file: lights.md, folder: missing}]"} {
		writeRaw(t, filepath.Join(src, "index.yaml"), index)
		_, err = Load(path)
		require.Error(t, err)
	}
}

func TestNodeStartupReportsMissingSkillsWithoutRefusing(t *testing.T) {
	_, path := skillsNode(t, skillSource(t, "lights"))
	cfg, problems, err := LoadForStartup(path)
	require.NoError(t, err)
	require.NotNil(t, cfg)
	require.Len(t, problems, 1)
	assert.ErrorContains(t, problems[0], `tag "books" names unknown skill "shelve"`)
	_, err = Load(path)
	assert.ErrorContains(t, err, "shelve")
}
