package migrate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.yaml.in/yaml/v3"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/harvest"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/trigger"
)

const sourceText = `description: weekly reports
profile:
  backend: claude-code
  startup:
    command: claude --model sonnet --allowed-tools {tools}
    ready_timeout: 60s
  transcript:
    format: claude-code
tags: [reports, extra]
tools: [Read]
workdir:
  files:
    CLAUDE.md: write the report
`

type node struct {
	t      *testing.T
	root   string
	config string
	state  string
}

func newNode(t *testing.T, cfgExtra string) *node {
	t.Helper()
	root := t.TempDir()
	n := &node{t: t, root: root, config: filepath.Join(root, "pao.yaml"), state: filepath.Join(root, "state")}
	n.write("pao.yaml", "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\ntags:\n  reports: {}\n  extra: {}\n  review: {}\nrecipes_dir: sources\n"+cfgExtra)
	require.NoError(t, os.MkdirAll(filepath.Join(root, "profiles"), 0o755))
	return n
}

func (n *node) write(rel, body string) {
	n.t.Helper()
	p := filepath.Join(n.root, rel)
	require.NoError(n.t, os.MkdirAll(filepath.Dir(p), 0o755))
	require.NoError(n.t, os.WriteFile(p, []byte(body), 0o600))
}

func (n *node) read(rel string) string {
	n.t.Helper()
	b, err := os.ReadFile(filepath.Join(n.root, rel))
	require.NoError(n.t, err)
	return string(b)
}

func (n *node) exists(rel string) bool {
	_, err := os.Stat(filepath.Join(n.root, rel))
	return err == nil
}

func (n *node) trig(name string, tags []string) {
	n.t.Helper()
	tr := trigger.Trigger{Name: name, Owner: "operator", Signal: trigger.Signal{Kind: "time", Weekly: "Sun 07:30"}, State: "active", Created: time.Now().UTC(),
		Task: trigger.Spec{Title: "Report", Description: "Summarize.", Done: "Posted.", Tags: tags}}
	b, err := json.Marshal(tr)
	require.NoError(n.t, err)
	n.write("state/triggers/"+name+".json", string(b))
}

func (n *node) put(folder, id string, st task.Status, tags []string) {
	n.t.Helper()
	require.NoError(n.t, (&task.Store{Root: filepath.Join(n.state, "tasks")}).Put(folder, task.Task{ID: id, Title: "T", Description: "D", Done: "X", Tags: tags, Owner: "operator", Status: st, Created: time.Now().UTC()}))
}

func (n *node) manifest(id, agent, source string) {
	n.t.Helper()
	b, err := json.MarshalIndent(harvest.Manifest{ID: id, Agent: agent, LegacyOrigin: source, Complete: true, Tags: []string{"reports"}, Time: time.Now().UTC()}, "", "  ")
	require.NoError(n.t, err)
	n.write("state/harvest/"+id+"/manifest.json", string(b))
}

func opts(n *node) Options {
	return Options{Config: n.config, Now: func() time.Time { return time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC) }}
}

func TestMigrateConvertsRewritesReindexesAndRollsBack(t *testing.T) {
	n := newNode(t, "")
	n.write("sources/weekly.yaml", sourceText)
	n.trig("weekly-report", []string{"reports"})
	n.put("open", "t-20261226-100000-aaaaaa", task.Open, []string{"reports"})
	n.put("archive", "t-20261226-090000-bbbbbb", task.Done, []string{"reports"})
	n.manifest("h1", "a", "weekly")
	n.manifest("h2", "weekly-0a1b2c", "")
	n.manifest("h3", "someone-else", "")
	origCfg := n.read("pao.yaml")

	// planning writes nothing
	rep, err := Run(opts(n))
	require.NoError(t, err)
	assert.Empty(t, rep.Problems)
	assert.False(t, rep.Applied)
	assert.False(t, n.exists("profiles/claude-weekly.yaml"))
	assert.Equal(t, origCfg, n.read("pao.yaml"))

	o := opts(n)
	o.Apply = true
	o.Names = map[string]string{"weekly": "claude-weekly"}
	rep, err = Run(o)
	require.NoError(t, err)
	require.True(t, rep.Applied)
	assert.Equal(t, []Conversion{{Source: "weekly", Profile: "claude-weekly", File: filepath.Join(n.root, "profiles", "claude-weekly.yaml"), Tags: []string{"reports", "extra"}, Action: "create"}}, rep.Conversions)

	// the profile holds the runtime and workdir settings and no tags
	prof := n.read("profiles/claude-weekly.yaml")
	assert.Contains(t, prof, "launch_tools:")
	assert.Contains(t, prof, "CLAUDE.md: write the report")
	assert.NotContains(t, prof, "tags")
	// the node loads it
	cfg, err := config.Load(n.config)
	require.NoError(t, err, "the converted node loads, without recipes_dir")
	assert.NotContains(t, n.read("pao.yaml"), "recipes_dir")
	_ = cfg

	// a trigger and a task now name the profile
	tr, err := (&trigger.Store{Dir: filepath.Join(n.state, "triggers")}).Get("weekly-report")
	require.NoError(t, err)
	assert.Equal(t, "claude-weekly", tr.Task.Profile)
	got, _, err := (&task.Store{Root: filepath.Join(n.state, "tasks")}).Get("t-20261226-100000-aaaaaa")
	require.NoError(t, err)
	assert.Equal(t, "claude-weekly", got.Profile)
	assert.Equal(t, task.FieldProfile, got.Log[len(got.Log)-1].Field)
	// what is over stays as it was
	arch, _, err := (&task.Store{Root: filepath.Join(n.state, "tasks")}).Get("t-20261226-090000-bbbbbb")
	require.NoError(t, err)
	assert.Empty(t, arch.Profile)
	assert.Contains(t, rep.Notes[0], "extra")

	// harvests: the named one and the generated-name one are attributed, the unknown is not
	assert.Equal(t, 2, rep.Harvests.Attributed)
	assert.Equal(t, 1, rep.Harvests.Unattributed)
	var m1, m2, m3 harvest.Manifest
	require.NoError(t, json.Unmarshal([]byte(n.read("state/harvest/h1/manifest.json")), &m1))
	assert.Equal(t, "claude-weekly", m1.Profile)
	assert.Equal(t, "weekly", m1.LegacyOrigin, "the original provenance stays")
	require.NoError(t, json.Unmarshal([]byte(n.read("state/harvest/h2/manifest.json")), &m2))
	assert.Equal(t, "claude-weekly", m2.Profile)
	assert.Equal(t, "weekly-0a1b2c", m2.Agent)
	require.NoError(t, json.Unmarshal([]byte(n.read("state/harvest/h3/manifest.json")), &m3))
	assert.Empty(t, m3.LegacyOrigin)
	assert.Empty(t, m3.Profile)

	// the sources directory is out of use, and the map is kept with the backup
	assert.False(t, n.exists("sources"))
	assert.Contains(t, rep.Backup, filepath.Join("state", "migration"))
	assert.JSONEq(t, `{"weekly":"claude-weekly"}`, mustRead(t, filepath.Join(rep.Backup, mapFile)))

	// rollback puts it all back
	require.NoError(t, Rollback(rep.Backup))
	assert.Equal(t, origCfg, n.read("pao.yaml"))
	assert.False(t, n.exists("profiles/claude-weekly.yaml"))
	assert.True(t, n.exists("sources/weekly.yaml"))
	tr, err = (&trigger.Store{Dir: filepath.Join(n.state, "triggers")}).Get("weekly-report")
	require.NoError(t, err)
	assert.Empty(t, tr.Task.Profile)
	require.NoError(t, json.Unmarshal([]byte(n.read("state/harvest/h1/manifest.json")), &m1))
	back, _, err := (&task.Store{Root: filepath.Join(n.state, "tasks")}).Get("t-20261226-100000-aaaaaa")
	require.NoError(t, err)
	assert.Empty(t, back.Profile)
}

func mustRead(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	require.NoError(t, err)
	return string(b)
}

func TestMigrateReportsCollisionsAndNeverOverwrites(t *testing.T) {
	n := newNode(t, "")
	n.write("sources/weekly.yaml", sourceText)
	n.write("profiles/weekly.yaml", "backend: claude-code\nstartup:\n  command: claude\n  ready_timeout: 60s\ntranscript:\n  format: claude-code\n")
	o := opts(n)
	o.Apply = true
	rep, err := Run(o)
	require.ErrorIs(t, err, ErrBlocked)
	require.Len(t, rep.Problems, 1)
	assert.Contains(t, rep.Problems[0], "not overwritten")
	assert.Contains(t, n.read("profiles/weekly.yaml"), "command: claude\n")
	assert.True(t, n.exists("sources/weekly.yaml"))

	// another name resolves it
	o.Names = map[string]string{"weekly": "weekly-report"}
	rep, err = Run(o)
	require.NoError(t, err)
	assert.Equal(t, "weekly-report", rep.Conversions[0].Profile)
}

func TestMigrateReusesAnIdenticalProfile(t *testing.T) {
	n := newNode(t, "")
	n.write("sources/weekly.yaml", sourceText)
	_, err := Run(func() Options { o := opts(n); o.Apply = true; return o }())
	require.NoError(t, err)
	// the sources come back, as for a retry on the converted node
	n.write("state/recipes/weekly.yaml", sourceText)
	rep, err := Run(opts(n))
	require.NoError(t, err)
	assert.Equal(t, "reuse", rep.Conversions[0].Action)
	assert.Empty(t, rep.Problems)
}

func TestMigrateNeedsAChoiceWhereTagsMatchSeveralOrNone(t *testing.T) {
	n := newNode(t, "")
	n.write("sources/weekly.yaml", sourceText)
	n.write("sources/daily.yaml", sourceText)
	n.trig("many", []string{"reports"})
	n.trig("none", []string{"review"})
	rep, err := Run(opts(n))
	require.NoError(t, err)
	assert.Len(t, rep.Problems, 2)
	assert.Contains(t, rep.Problems[0], "several sources carried its tags: daily, weekly")
	assert.Contains(t, rep.Problems[1], "no source carried its tags")

	o := opts(n)
	o.Assign = map[string]string{"trigger/many": "daily", "trigger/none": "weekly"}
	rep, err = Run(o)
	require.NoError(t, err)
	assert.Empty(t, rep.Problems)
}

func TestMigrateRejectsAnUndefinedTagByName(t *testing.T) {
	n := newNode(t, "")
	n.write("sources/weekly.yaml", sourceText)
	n.trig("typo", []string{"reprots"})
	// the source carries "reports" but the trigger misspells it, so nothing matches
	o := opts(n)
	o.Assign = map[string]string{"trigger/typo": "weekly"}
	rep, err := Run(o)
	require.NoError(t, err)
	require.Len(t, rep.Problems, 1)
	assert.Equal(t, `trigger/typo: undefined tag "reprots" in node configuration (did you mean "reports"?)`, rep.Problems[0])
}

func TestMigrateLetsActiveRunsFinishFirst(t *testing.T) {
	n := newNode(t, "")
	n.write("sources/weekly.yaml", sourceText)
	n.put("open", "t-20261226-100000-aaaaaa", task.Running, []string{"reports"})
	o := opts(n)
	o.Apply = true
	_, err := Run(o)
	require.ErrorIs(t, err, ErrBlocked)
	assert.True(t, n.exists("sources/weekly.yaml"))
	assert.False(t, n.exists("profiles/weekly.yaml"))
}

func TestStaleReferencesAreDiagnosed(t *testing.T) {
	n := newNode(t, "")
	_, err := config.Load(n.config)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "recipes_dir")
	assert.Contains(t, err.Error(), "pao config migrate-profiles")

	n.write("state/triggers/old.json", `{"name":"old","owner":"operator","signal":{"kind":"time","weekly":"Sun 07:30"},"state":"active","created":"2026-12-01T00:00:00Z","task":{"recipe":"weekly","title":"T","description":"D","done":"X","tags":["reports"]}}`)
	_, err = (&trigger.Store{Dir: filepath.Join(n.state, "triggers")}).Get("old")
	require.Error(t, err)
	assert.Contains(t, err.Error(), `names source "weekly"`)
	assert.Contains(t, err.Error(), "pao config migrate-profiles")
}

func TestMigrateKeepsAnExplicitToolPolicy(t *testing.T) {
	for name, tools := range map[string]string{"all": "all", "empty": "[]"} {
		t.Run(name, func(t *testing.T) {
			n := newNode(t, "")
			// the tools policy sits under profile:
			n.write("sources/weekly.yaml", "profile:\n  backend: claude-code\n  startup:\n    command: claude\n    ready_timeout: 60s\n  transcript:\n    format: claude-code\n  tools:\n    disable: "+tools+"\ntags: [reports]\n")
			o := opts(n)
			o.Apply = true
			rep, err := Run(o)
			require.NoError(t, err, rep.Problems)
			var got core.Profile
			require.NoError(t, yaml.Unmarshal([]byte(n.read("profiles/weekly.yaml")), &got))
			require.True(t, got.Tools.Set())
			if name == "all" {
				assert.True(t, got.Tools.All)
			} else {
				require.NotNil(t, got.Tools.Disable)
				assert.Empty(t, *got.Tools.Disable)
			}
		})
	}
}

func TestMigrateKeepsAnEmptyWorkdirFileAndTellsProfilesApart(t *testing.T) {
	n := newNode(t, "")
	body := func(files string) string {
		return "profile:\n  backend: claude-code\n  startup:\n    command: claude\n    ready_timeout: 60s\n  transcript:\n    format: claude-code\ntags: [reports]\nworkdir:\n  files:\n" + files
	}
	n.write("sources/weekly.yaml", body("    CLAUDE.md: hi\n    marker: \"\"\n"))
	o := opts(n)
	o.Apply = true
	rep, err := Run(o)
	require.NoError(t, err, rep.Problems)
	var got core.Profile
	require.NoError(t, yaml.Unmarshal([]byte(n.read("profiles/weekly.yaml")), &got))
	assert.Equal(t, map[string]string{"CLAUDE.md": "hi", "marker": ""}, got.Fresh.Files)

	// the same source is the same profile; one without the empty file is not
	n.write("state/recipes/weekly.yaml", body("    CLAUDE.md: hi\n    marker: \"\"\n"))
	rep, err = Run(opts(n))
	require.NoError(t, err)
	assert.Equal(t, "reuse", rep.Conversions[0].Action)
	n.write("state/recipes/weekly.yaml", body("    CLAUDE.md: hi\n"))
	rep, err = Run(opts(n))
	require.NoError(t, err)
	assert.NotEmpty(t, rep.Problems)
}

func TestMigrateRefusesTwoSourcesForOneProfile(t *testing.T) {
	n := newNode(t, "")
	n.write("sources/weekly.yaml", sourceText)
	n.write("sources/daily.yaml", sourceText)
	o := opts(n)
	o.Names = map[string]string{"daily": "weekly"}
	rep, err := Run(o)
	require.NoError(t, err)
	require.Len(t, rep.Problems, 1)
	assert.Contains(t, rep.Problems[0], "already the destination of source")
}

func TestMigrateIndexesRenamedAndSameNameHistoriesByProfile(t *testing.T) {
	n := newNode(t, "")
	n.write("sources/weekly.yaml", sourceText)
	n.write("sources/daily.yaml", sourceText)
	n.manifest("h1", "a", "weekly")
	n.manifest("h2", "b", "daily")
	o := opts(n)
	o.Apply = true
	o.Names = map[string]string{"weekly": "converted"}
	_, err := Run(o)
	require.NoError(t, err)
	for id, want := range map[string][2]string{"h1": {"converted", "weekly"}, "h2": {"daily", "daily"}} {
		var m harvest.Manifest
		require.NoError(t, json.Unmarshal([]byte(n.read("state/harvest/"+id+"/manifest.json")), &m))
		assert.Equal(t, want[0], m.Profile, id)
		assert.Equal(t, want[1], m.LegacyOrigin, id)
		assert.True(t, m.InLineage(want[0]), id)
	}
}

func (n *node) legacyTrigger(name, top, inTask string) {
	n.t.Helper()
	m := map[string]any{"name": name, "owner": "operator", "state": "active", "created": time.Now().UTC(),
		"signal": map[string]any{"kind": "time", "weekly": "Sun 07:30"},
		"task":   map[string]any{"title": "Report", "description": "Summarize.", "done": "Posted.", "tags": []string{"reports"}}}
	if top != "" {
		m["recipe"] = top
	}
	if inTask != "" {
		m["task"].(map[string]any)["recipe"] = inTask
	}
	b, err := json.Marshal(m)
	require.NoError(n.t, err)
	n.write("state/triggers/"+name+".json", string(b))
}

func TestMigrateResolvesATriggersNamedSourceNotByTags(t *testing.T) {
	n := newNode(t, "")
	n.write("sources/daily.yaml", sourceText)
	n.write("sources/weekly.yaml", sourceText)
	n.legacyTrigger("pinned", "", "weekly")
	o := opts(n)
	o.Apply = true
	o.Names = map[string]string{"weekly": "claude-weekly"}
	o.Assign = map[string]string{}
	rep, err := Run(o)
	require.NoError(t, err)
	require.Empty(t, rep.Problems)
	tr, err := (&trigger.Store{Dir: filepath.Join(n.state, "triggers")}).Get("pinned")
	require.NoError(t, err)
	assert.Equal(t, "claude-weekly", tr.Task.Profile)
}

func TestMigrateBlocksATriggerNamingAnUnknownSource(t *testing.T) {
	n := newNode(t, "")
	n.write("sources/daily.yaml", sourceText)
	n.legacyTrigger("pinned", "", "gone")
	before := n.read("state/triggers/pinned.json")
	o := opts(n)
	o.Apply = true
	rep, err := Run(o)
	require.ErrorIs(t, err, ErrBlocked)
	require.Len(t, rep.Problems, 1)
	assert.Contains(t, rep.Problems[0], `names source "gone"`)
	assert.Equal(t, before, n.read("state/triggers/pinned.json"))
	assert.True(t, n.exists("sources/daily.yaml"))
}

func TestMigrateKeepsAnEarlierBackupWhenTheClockRepeats(t *testing.T) {
	n := newNode(t, "")
	n.write("sources/weekly.yaml", sourceText)
	first := filepath.Join(n.state, "migration", "sources-20261226T120000Z")
	require.NoError(t, os.MkdirAll(first, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(first, backupFile), []byte("earlier"), 0o600))
	o := opts(n)
	o.Apply = true
	rep, err := Run(o)
	require.NoError(t, err)
	assert.NotEqual(t, first, rep.Backup)
	assert.Equal(t, "earlier", mustRead(t, filepath.Join(first, backupFile)))
	require.NoError(t, Rollback(rep.Backup))
	assert.True(t, n.exists("sources/weekly.yaml"))
}
