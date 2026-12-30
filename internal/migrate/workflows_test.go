package migrate

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/launch"
	"github.com/yaad-index/personal-agent-orchestrator/internal/skills"
)

func workflowProfile(instructions string, tools string) string {
	return `description: ` + instructions + `
backend: claude-code
model: sonnet
instructions: CLAUDE.md
startup:
  command: "run-agent --model {model} --allow {tools}"
  ready_pattern: "READY>"
  ready_timeout: 30s
transcript:
  format: harness-jsonl
workdir:
  files:
    CLAUDE.md: ` + instructions + `
tools: ` + tools + `
`
}

func workflowNode(t *testing.T, profiles map[string]string) (cfg, root string) {
	t.Helper()
	root = t.TempDir()
	skillsDir := filepath.Join(root, "skills")
	require.NoError(t, os.MkdirAll(skillsDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(skillsDir, "index.yaml"), []byte("skills: []\n"), 0600))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "profiles"), 0o755))
	cfg = filepath.Join(root, "pao.yaml")
	require.NoError(t, os.WriteFile(cfg, []byte("# my node\nnode: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\nskills: "+skillsDir+"\ntags:\n  reports: {}\n"), 0o600))
	for name, body := range profiles {
		require.NoError(t, os.WriteFile(filepath.Join(root, "profiles", name+".yaml"), []byte(body), 0o600))
	}
	return cfg, root
}

func TestWorkflowProfilesBecomeABasicProfilePlusTagsAndSkills(t *testing.T) {
	cfg, root := workflowNode(t, map[string]string{
		"reviewer": workflowProfile("Review pull requests.", "[Read, Grep, Glob]"),
		"writer":   workflowProfile("Write reports.", "[Read, Bash, Edit]"),
		"plain":    "backend: claude-code\nmodel: opus\nstartup:\n  command: \"run-agent --model {model}\"\n  ready_pattern: \"READY>\"\n  ready_timeout: 30s\ntranscript:\n  format: harness-jsonl\n",
	})
	opts := WorkflowOptions{Config: cfg, Now: func() time.Time { return time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC) }}

	plan, err := Workflows(opts)
	require.NoError(t, err)
	assert.False(t, plan.Applied)
	assert.Empty(t, plan.Problems)
	require.Len(t, plan.Reductions, 2, "the plain profile is already basic")
	rev, wri := plan.Reductions[0], plan.Reductions[1]
	assert.Equal(t, Reduction{Profile: "reviewer", Basic: "claude-code-sonnet", Action: "create", Tag: "reviewer", LaunchTools: []string{"Grep", "Glob"}, Skill: "reviewer"}, rev)
	assert.Equal(t, "claude-code-sonnet", wri.Basic)
	assert.Equal(t, "reuse", wri.Action, "two workflows on one model share its basic profile")
	assert.Equal(t, []string{"Edit"}, wri.LaunchTools)
	_, err = os.Stat(filepath.Join(root, "profiles", "claude-code-sonnet.yaml"))
	assert.True(t, os.IsNotExist(err), "a plan writes nothing")

	opts.Apply = true
	rep, err := Workflows(opts)
	require.NoError(t, err)
	require.True(t, rep.Applied)

	// the basic profile is a provider-model pair: no instructions text, no extra tools
	set, err := launch.LoadDir(filepath.Join(root, "profiles"))
	require.NoError(t, err)
	assert.Equal(t, []string{"claude-code-sonnet", "plain"}, set.Names(), "the workflow profiles are retired")
	basic, _ := set.Get("claude-code-sonnet")
	assert.Equal(t, "sonnet", basic.Model)
	assert.Equal(t, "", basic.Fresh.Files["CLAUDE.md"])
	assert.Equal(t, "CLAUDE.md", basic.Instructions, "kept, so the tags' skills are delivered into it")
	assert.Equal(t, BaseTools, basic.LaunchTools)
	assert.Empty(t, basic.Description)

	// the node loads with the tags, which carry what the profiles carried
	loaded, err := config.Load(cfg)
	require.NoError(t, err)
	tags := loaded.Orchestrator.Tags
	assert.Equal(t, config.Bundle{LaunchTools: []string{"Grep", "Glob"}, Skills: []string{"reviewer"}}, tags["reviewer"])
	assert.Equal(t, config.Bundle{LaunchTools: []string{"Edit"}, Skills: []string{"writer"}}, tags["writer"])
	assert.Contains(t, tags, "reports", "the operator's own tags stay")
	text, err := os.ReadFile(cfg)
	require.NoError(t, err)
	assert.Contains(t, string(text), "# my node", "the operator's comments stay")

	// the instructions are skills
	idx, err := skills.Load(loaded.Orchestrator.Skills)
	require.NoError(t, err)
	s, ok := idx.Get("reviewer")
	require.True(t, ok)
	body, err := os.ReadFile(idx.Path(s))
	require.NoError(t, err)
	assert.Equal(t, "Review pull requests.", string(body))

	// and the map is kept with the backup, which rolls the migration back
	assert.FileExists(t, filepath.Join(rep.Backup, workflowMapFile))
	require.NoError(t, Rollback(rep.Backup))
	set, err = launch.LoadDir(filepath.Join(root, "profiles"))
	require.NoError(t, err)
	assert.Equal(t, []string{"plain", "reviewer", "writer"}, set.Names())
	rolled, err := os.ReadFile(cfg)
	require.NoError(t, err)
	assert.NotContains(t, string(rolled), "reviewer")
	_, err = os.Stat(filepath.Join(loaded.Orchestrator.Skills, "reviewer.md"))
	assert.True(t, os.IsNotExist(err))
}

func TestAWorkflowTagNeverTakesAProfilesName(t *testing.T) {
	// the profile is reduced in place, and a launch of it attaches a tag of its
	// own name, which must not be the one that carries the workflow
	cfg, root := workflowNode(t, map[string]string{"claude-code-sonnet": workflowProfile("Review.", "[Read, Grep]")})
	rep, err := Workflows(WorkflowOptions{Config: cfg, Apply: true})
	require.NoError(t, err)
	require.Len(t, rep.Reductions, 1)
	assert.Equal(t, "claude-code-sonnet", rep.Reductions[0].Basic)
	assert.Equal(t, "claude-code-sonnet-workflow", rep.Reductions[0].Tag)
	set, err := launch.LoadDir(filepath.Join(root, "profiles"))
	require.NoError(t, err)
	d, ok := set.Get("claude-code-sonnet")
	require.True(t, ok)
	assert.Equal(t, BaseTools, d.LaunchTools, "rewritten in place")
}

func TestAWorkflowMigrationNeverOverwritesADifferentProfile(t *testing.T) {
	other := workflowProfile("x", "[Read]")
	cfg, root := workflowNode(t, map[string]string{
		"reviewer":           workflowProfile("Review.", "[Read, Grep]"),
		"claude-code-sonnet": "backend: claude-code\nmodel: sonnet\nlevels: {}\nstartup:\n  command: \"run-agent --model {model} --other\"\n  ready_pattern: \"READY>\"\n  ready_timeout: 30s\ntranscript:\n  format: harness-jsonl\n",
	})
	_ = other
	rep, err := Workflows(WorkflowOptions{Config: cfg, Apply: true})
	assert.ErrorIs(t, err, ErrBlocked)
	require.Len(t, rep.Problems, 1)
	assert.Contains(t, rep.Problems[0], "sets something else")
	_, serr := os.Stat(filepath.Join(root, "profiles", "reviewer.yaml"))
	assert.NoError(t, serr, "nothing was written")

	rep, err = Workflows(WorkflowOptions{Config: cfg, Apply: true, Names: map[string]string{"reviewer": "sonnet-reviews"}})
	require.NoError(t, err)
	assert.Equal(t, "sonnet-reviews", rep.Reductions[0].Basic)
}

func TestAWorkflowTagIsAddedToTheTasksAndTriggersThatNamedTheProfile(t *testing.T) {
	cfg, root := workflowNode(t, map[string]string{"reviewer": workflowProfile("Review.", "[Read, Grep]")})
	require.NoError(t, os.MkdirAll(filepath.Join(root, "state", "triggers"), 0o755))
	trig := `{"name":"nightly","owner":"operator","signal":{"kind":"manual"},"task":{"profile":"reviewer","tags":["reports"],"title":"t","description":"d","done":"x"},"state":"active","created":"2026-12-01T00:00:00Z"}`
	require.NoError(t, os.WriteFile(filepath.Join(root, "state", "triggers", "nightly.json"), []byte(trig), 0o600))
	rep, err := Workflows(WorkflowOptions{Config: cfg})
	require.NoError(t, err)
	assert.Empty(t, rep.Problems)
	assert.Equal(t, []Rewrite{{Kind: "trigger", ID: "nightly", Profile: "claude-code-sonnet", Extra: []string{"reviewer"}}}, rep.Rewrites)
}

func TestACodexProfilesSandboxMovesToATag(t *testing.T) {
	p := filepath.Join(t.TempDir(), "reviewer.yaml")
	require.NoError(t, os.WriteFile(p, []byte(`account: personal
share_login: true
backend: codex
inherit: [instructions, mcp, skills, settings]
instructions: AGENTS.md
startup:
  command: codex -c forced_login_method=chatgpt --sandbox read-only --enable shell_tool
  ready_pattern: 'for shortcuts'
  ready_timeout: 120s
transcript:
  format: codex
workdir:
  git:
    url: https://example.com/<owner>/<repo>.git
    dir: repo
`), 0o600))
	d, err := launch.Parse(p)
	require.NoError(t, err)
	r, ok := reduce(d, config.Loader{}.Drivers())
	require.True(t, ok)
	assert.Equal(t, "read-only", r.sandbox)
	assert.Equal(t, "codex -c forced_login_method=chatgpt", r.basic.Startup.Command)
	assert.Equal(t, "codex-personal", basicName(d))

	var out map[string]any
	data, _, err := render(r.basic)
	require.NoError(t, err)
	require.NoError(t, yaml.Unmarshal(data, &out))
	assert.NotContains(t, out, "launch_tools")
}

func TestTwoWorkflowsNeverShareATag(t *testing.T) {
	// foo is reduced in place, so its tag becomes foo-workflow, which is also
	// the name of the other profile's own tag
	cfg, _ := workflowNode(t, map[string]string{
		"foo":          workflowProfile("Foo.", "[Read, Grep]"),
		"foo-workflow": workflowProfile("Other.", "[Read, Edit]"),
	})
	rep, err := Workflows(WorkflowOptions{Config: cfg, Apply: true, Names: map[string]string{"foo": "foo", "foo-workflow": "bar"}})
	require.NoError(t, err)
	require.Empty(t, rep.Problems)
	require.Len(t, rep.Reductions, 2)
	tags := map[string]string{}
	for _, r := range rep.Reductions {
		assert.NotContains(t, tags, r.Tag, "one tag per workflow")
		tags[r.Tag] = r.Profile
	}
	loaded, err := config.Load(cfg)
	require.NoError(t, err)
	got := loaded.Orchestrator.Tags
	for tag, profile := range tags {
		want := []string{"Grep"}
		if profile == "foo-workflow" {
			want = []string{"Edit"}
		}
		assert.Equal(t, want, got[tag].LaunchTools, "tag %s keeps the tools of %s", tag, profile)
	}
}
