package daemon

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/identity"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// sourced lists subjects with their own skills sources, by name.
type sourced map[string]string

func (s sourced) Subjects() ([]identity.Subject, error) {
	out := make([]identity.Subject, 0, len(s))
	for n, src := range s {
		out = append(out, identity.Subject{Name: n, Skills: src})
	}
	return out, nil
}

// skillDir is a skills source holding the named skills.
func skillDir(t *testing.T, names ...string) string {
	t.Helper()
	dir := t.TempDir()
	index := "skills:\n"
	for _, n := range names {
		require.NoError(t, os.WriteFile(filepath.Join(dir, n+".md"), []byte("# "+n+"\n"), 0o600))
		index += "  - {name: " + n + ", file: " + n + ".md, description: about " + n + "}\n"
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "index.yaml"), []byte(index), 0o600))
	return dir
}

func skilled(name, user string, tags ...string) core.Profile {
	return core.Profile{Name: name, User: user, Tags: tags, Instructions: "CLAUDE.md", Transcript: core.Transcript{Format: "claude-code"}}
}

func TestAnAgentSavedWhileTheNodeRunsHasItsSkillsLookedUpInItsUsersSourceThenTheNodes(t *testing.T) {
	o := config.Orchestrator{
		Skills: skillDir(t, "shelve"),
		Tags:   map[string]config.Bundle{"books": {Skills: []string{"shelve", "lights"}}},
	}
	check := savedProfileCheck(registry.New(), o, sourced{"alice": skillDir(t, "lights"), "bob": ""})

	assert.NoError(t, check(skilled("a", "alice", "alice", "books")), "lights from alice's own, shelve from the node's")
	err := check(skilled("b", "bob", "bob", "books"))
	assert.ErrorContains(t, err, `skill "lights", which is in no skills source it looks in (the node's `, "bob keeps none: the node's alone")
	assert.ErrorContains(t, check(skilled("c", "", "books")), `skill "lights"`, "no user: the node's alone")
	assert.NoError(t, check(skilled("d", "bob", "bob")), "no skills, nothing to look up")

	broken := sourced{"alice": t.TempDir()}
	assert.ErrorContains(t, savedProfileCheck(registry.New(), o, broken)(skilled("a", "alice", "alice", "books")), "index.yaml",
		"a source whose index does not read: a save is refused, since what it holds cannot be checked")
}

func TestANodeStartingWarnsOfAnAgentsMissingSkillsAndDoesNotRefuseIt(t *testing.T) {
	var logged bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	o := config.Orchestrator{
		Skills: skillDir(t, "shelve"),
		Tags:   map[string]config.Bundle{"books": {Skills: []string{"shelve", "lights"}}},
	}
	warnSkillProblems(sourced{"alice": t.TempDir()}, o, []core.Profile{
		skilled("a", "alice", "alice", "books"),
		skilled("b", "", "books"),
		skilled("c", "", "none"),
	})
	out := logged.String()
	assert.Contains(t, out, "agent=a")
	assert.Contains(t, out, "index.yaml", "alice's source has no index")
	assert.Contains(t, out, "agent=b")
	assert.Contains(t, out, `skill \"lights\"`)
	assert.NotContains(t, out, "agent=c")
}

func TestARecipeWhoseSkillsAreNotInTheNodesSourceFailsTheLoad(t *testing.T) {
	dir := t.TempDir()
	recipe := "name: r\ntags: [books]\nprofile:\n  backend: claude-code\n  instructions: CLAUDE.md\n" +
		"  startup:\n    command: run\n    ready_pattern: R\n    ready_timeout: 5s\n  transcript:\n    format: claude-code\nworkdir:\n  files:\n    README.md: hi\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "r.yaml"), []byte(recipe), 0o600))
	o := config.Orchestrator{RecipesDir: dir, Skills: skillDir(t, "shelve"), Tags: map[string]config.Bundle{"books": {Skills: []string{"shelve"}}}}
	require.NoError(t, loadErr(t, o))

	o.Tags["books"] = config.Bundle{Skills: []string{"shelve", "lights"}}
	err := loadErr(t, o)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "r.yaml")
	assert.Contains(t, err.Error(), `skill "lights"`)

	noFile := "name: r\ntags: [books]\nprofile:\n  backend: claude-code\n" +
		"  startup:\n    command: run\n    ready_pattern: R\n    ready_timeout: 5s\n  transcript:\n    format: claude-code\nworkdir:\n  files:\n    README.md: hi\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "r.yaml"), []byte(noFile), 0o600))
	assert.ErrorContains(t, loadErr(t, o), "names no instructions file")
}

func TestASpawnWhoseTagsCarrySkillsNeedsAnInstructionsFile(t *testing.T) {
	o := config.Orchestrator{Tags: map[string]config.Bundle{"books": {Skills: []string{"shelve"}}}}
	check := tempProfileCheck(fixed(o))
	p := skilled("t", "", "books")
	p.Backend = "claude-code"
	assert.NoError(t, check(p))
	p.Instructions = ""
	assert.ErrorContains(t, check(p), "names no instructions file", "extra tags at spawn are checked too")
}

// told collects what the operator is told.
type told []string

func (t *told) tell(_ context.Context, text string) { *t = append(*t, text) }

// noticed collects the notices sent to agents, as "agent: text".
type noticed []string

func (n *noticed) notice(_ context.Context, agent, text string) error {
	*n = append(*n, agent+": "+text)
	return nil
}

func deliverer(o config.Orchestrator, ids subjectLister) (*skillRefresher, *told) {
	var t told
	var n noticed
	return newSkillRefresher(skillDeliverer{o: fixed(o), ids: ids}, registry.New(), time.Hour, t.tell, n.notice), &t
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	require.NoError(t, err)
	return string(b)
}

func TestAnAgentsSkillsAreDeliveredFromItsUsersSourceThenTheNodes(t *testing.T) {
	user := skillDir(t, "lights")
	require.NoError(t, os.WriteFile(filepath.Join(user, "lights.md"), []byte("# alice's lights\n"), 0o600))
	o := config.Orchestrator{Skills: skillDir(t, "shelve", "lights"), Tags: map[string]config.Bundle{"books": {Skills: []string{"shelve", "lights"}}}}
	d, said := deliverer(o, sourced{"alice": user})
	wd := t.TempDir()
	p := skilled("a", "alice", "alice", "books")
	p.Workdir = wd

	d.atStart(context.Background(), p)
	assert.Empty(t, *said)
	assert.Equal(t, "# alice's lights\n", readFile(t, filepath.Join(wd, ".pao", "skills", "lights.md")), "alice's own over the node's")
	assert.Equal(t, "# shelve\n", readFile(t, filepath.Join(wd, ".pao", "skills", "shelve.md")))
	assert.Contains(t, readFile(t, filepath.Join(wd, "CLAUDE.md")), "`shelve` (.pao/skills/shelve.md): about shelve")

	p.User, p.Tags = "bob", []string{"bob", "books"}
	d.atStart(context.Background(), p)
	assert.Equal(t, "# lights\n", readFile(t, filepath.Join(wd, ".pao", "skills", "lights.md")), "bob keeps none: the node's")
}

func TestASkillInNoSourceIsToldAndTheRestDelivered(t *testing.T) {
	o := config.Orchestrator{Skills: skillDir(t, "shelve"), Tags: map[string]config.Bundle{"books": {Skills: []string{"shelve", "lights"}}}}
	d, said := deliverer(o, sourced{})
	p := skilled("a", "", "books")
	p.Workdir = t.TempDir()
	d.atStart(context.Background(), p)
	require.Len(t, *said, 1)
	assert.Contains(t, (*said)[0], `agent "a": its tags carry skills in no source it looks in, so they were not delivered: lights`)
	assert.FileExists(t, filepath.Join(p.Workdir, ".pao", "skills", "shelve.md"))
	assert.NoFileExists(t, filepath.Join(p.Workdir, ".pao", "skills", "lights.md"))
}

func TestABrokenSourceLeavesAnAgentsSkillsAsTheyWere(t *testing.T) {
	user := skillDir(t, "lights")
	o := config.Orchestrator{Skills: skillDir(t, "shelve", "lights"), Tags: map[string]config.Bundle{"books": {Skills: []string{"shelve", "lights"}}}}
	d, said := deliverer(o, sourced{"alice": user})
	p := skilled("a", "alice", "alice", "books")
	p.Workdir = t.TempDir()
	d.atStart(context.Background(), p)
	before := readFile(t, filepath.Join(p.Workdir, "CLAUDE.md"))
	require.Empty(t, *said)

	require.NoError(t, os.WriteFile(filepath.Join(user, "index.yaml"), []byte("skills: [oops"), 0o600))
	d.atStart(context.Background(), p)
	require.Len(t, *said, 1)
	assert.Contains(t, (*said)[0], "left as they were")
	assert.Equal(t, before, readFile(t, filepath.Join(p.Workdir, "CLAUDE.md")), "not emptied, not switched to the node's")
	assert.Equal(t, "# lights\n", readFile(t, filepath.Join(p.Workdir, ".pao", "skills", "lights.md")))
}

func TestAnAgentWhoseTagsCarryNoSkillsHasThemTakenAway(t *testing.T) {
	o := config.Orchestrator{Skills: skillDir(t, "shelve"), Tags: map[string]config.Bundle{"books": {Skills: []string{"shelve"}}}}
	d, said := deliverer(o, sourced{})
	p := skilled("a", "", "books")
	p.Workdir = t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(p.Workdir, "CLAUDE.md"), []byte("# Mine\n"), 0o600))
	d.atStart(context.Background(), p)
	require.FileExists(t, filepath.Join(p.Workdir, ".pao", "skills", "shelve.md"))

	p.Tags = []string{"none"}
	require.NoError(t, os.WriteFile(filepath.Join(o.Skills, "index.yaml"), []byte("skills: [oops"), 0o600))
	d.atStart(context.Background(), p)
	assert.Empty(t, *said, "an agent with no skills reads no index, broken or not")
	assert.Equal(t, "# Mine\n", readFile(t, filepath.Join(p.Workdir, "CLAUDE.md")))
	assert.NoDirExists(t, filepath.Join(p.Workdir, ".pao"))
}

func TestAnInstructionsFilePaoDidNotDelimitIsToldAndLeft(t *testing.T) {
	o := config.Orchestrator{Skills: skillDir(t, "shelve"), Tags: map[string]config.Bundle{"books": {Skills: []string{"shelve"}}}}
	d, said := deliverer(o, sourced{})
	p := skilled("a", "", "books")
	p.Workdir = t.TempDir()
	broken := "# Mine\n<!-- pao:skills:begin -->\n"
	require.NoError(t, os.WriteFile(filepath.Join(p.Workdir, "CLAUDE.md"), []byte(broken), 0o600))
	d.atStart(context.Background(), p)
	require.Len(t, *said, 1)
	assert.Contains(t, (*said)[0], "CLAUDE.md was left as it was")
	assert.Equal(t, broken, readFile(t, filepath.Join(p.Workdir, "CLAUDE.md")))
	assert.FileExists(t, filepath.Join(p.Workdir, ".pao", "skills", "shelve.md"))

	require.NoError(t, os.RemoveAll(filepath.Join(p.Workdir, ".pao")))
	require.NoError(t, os.Symlink(t.TempDir(), filepath.Join(p.Workdir, ".pao")))
	*said = nil
	d.atStart(context.Background(), p)
	require.Len(t, *said, 1)
	assert.Contains(t, (*said)[0], "could not be delivered")
}

func TestAnAgentWithNowhereToListSkillsIsLeftAlone(t *testing.T) {
	o := config.Orchestrator{Skills: skillDir(t, "shelve"), Tags: map[string]config.Bundle{"books": {Skills: []string{"shelve"}}}}
	d, said := deliverer(o, sourced{})
	p := skilled("a", "", "books")
	p.Workdir = t.TempDir()
	p.Instructions = ""
	d.atStart(context.Background(), p)
	assert.Empty(t, *said)
	assert.NoDirExists(t, filepath.Join(p.Workdir, ".pao"))
}

// TestAnAgentsSkillsAreThereBeforeItsBackendStarts starts an agent whose
// backend, as its first act, copies its instructions file: what it copied is
// what a real backend would read at the start of its session (ADR-0070
// point 6).
func TestAnAgentsSkillsAreThereBeforeItsBackendStarts(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not installed")
	}
	var wd string
	n := startNodeWith(t, map[string]string{"bee": ""}, func(dir, _ string, cfg *config.Config) {
		wd = filepath.Join(dir, "bee-wd")
		require.NoError(t, os.MkdirAll(wd, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(wd, "CLAUDE.md"), []byte("# Bee\n"), 0o600))
		script := filepath.Join(dir, "reads-first.sh")
		require.NoError(t, os.WriteFile(script, []byte("#!/bin/bash\ncp \"$WD/CLAUDE.md\" \"$WD/seen-at-start\"\necho \"READY>\"\nwhile IFS= read -r line; do :; done\n"), 0o700))
		cfg.Orchestrator.Skills = skillDir(t, "shelve")
		cfg.Orchestrator.Tags = map[string]config.Bundle{"team": {Skills: []string{"shelve"}}}
		cfg.Profiles[0].Workdir = wd
		cfg.Profiles[0].Instructions = "CLAUDE.md"
		cfg.Profiles[0].Startup.Command = fmt.Sprintf("env WD=%s bash %s", wd, script)
		cfg.Profiles[0].Startup.ReadyTimeout = 10 * time.Second
	})
	require.NoError(t, n.client.AgentAction(context.Background(), "bee", "start"))
	require.Eventually(t, func() bool {
		_, err := os.Stat(filepath.Join(wd, "seen-at-start"))
		return err == nil
	}, 15*time.Second, 20*time.Millisecond)
	seen := readFile(t, filepath.Join(wd, "seen-at-start"))
	assert.True(t, strings.HasPrefix(seen, "# Bee\n\n<!-- pao:skills:begin -->"), "its own text, then the block")
	assert.Contains(t, seen, "`shelve` (.pao/skills/shelve.md): about shelve")
	assert.Equal(t, "# shelve\n", readFile(t, filepath.Join(wd, ".pao", "skills", "shelve.md")))
}

// running is a registry holding p, running.
func running(t *testing.T, p core.Profile) *registry.Registry {
	t.Helper()
	reg := registry.New()
	require.NoError(t, reg.Add(p))
	require.NoError(t, reg.SetState(p.Name, core.Running))
	return reg
}

func refresher(o config.Orchestrator, ids subjectLister, reg *registry.Registry) (*skillRefresher, *told, *noticed) {
	var t told
	var n noticed
	return newSkillRefresher(skillDeliverer{o: fixed(o), ids: ids}, reg, time.Hour, t.tell, n.notice), &t, &n
}

func TestARunningAgentIsToldOnceWhatChangedInItsSkills(t *testing.T) {
	src := skillDir(t, "shelve", "lights", "water")
	o := config.Orchestrator{Skills: src, Tags: map[string]config.Bundle{"books": {Skills: []string{"shelve", "lights"}}, "garden": {Skills: []string{"water"}}}}
	p := skilled("a", "", "books")
	p.Workdir = t.TempDir()
	reg := running(t, p)
	r, said, sent := refresher(o, sourced{}, reg)
	ctx := context.Background()

	r.atStart(ctx, p)
	r.refresh(ctx, "a")
	assert.Empty(t, *sent, "nothing changed: no notice, and none at start")

	require.NoError(t, os.WriteFile(filepath.Join(src, "shelve.md"), []byte("# shelve, revised\n"), 0o600))
	r.refresh(ctx, "a")
	require.Len(t, *sent, 1)
	assert.Equal(t, "a: Your skills changed (updated: shelve). The list in CLAUDE.md is current; read a skill's file again before you use it.", (*sent)[0])
	assert.Equal(t, "# shelve, revised\n", readFile(t, filepath.Join(p.Workdir, ".pao", "skills", "shelve.md")))
	r.refresh(ctx, "a")
	assert.Len(t, *sent, 1, "told once")

	_, err := reg.SetTags("a", []string{"garden", "books"})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(src, "index.yaml"), []byte("skills:\n  - {name: shelve, file: shelve.md, description: about shelve}\n  - {name: water, file: water.md, description: about water}\n  - {name: lights, file: lights.md, description: now about lamps}\n"), 0o600))
	r.refresh(ctx, "a")
	require.Len(t, *sent, 2)
	assert.Contains(t, (*sent)[1], "(added: water; updated: lights)", "a description changed is an update too")

	_, err = reg.SetTags("a", []string{"garden"})
	require.NoError(t, err)
	r.refresh(ctx, "a")
	require.Len(t, *sent, 3)
	assert.Contains(t, (*sent)[2], "(removed: lights, shelve)")
	assert.NoFileExists(t, filepath.Join(p.Workdir, ".pao", "skills", "shelve.md"))
	assert.Empty(t, *said)
}

func TestAProblemIsToldOnceUntilItChanges(t *testing.T) {
	src := skillDir(t, "shelve")
	o := config.Orchestrator{Skills: src, Tags: map[string]config.Bundle{"books": {Skills: []string{"shelve", "lights"}}}}
	p := skilled("a", "", "books")
	p.Workdir = t.TempDir()
	r, said, sent := refresher(o, sourced{}, running(t, p))
	ctx := context.Background()

	r.atStart(ctx, p)
	r.refresh(ctx, "a")
	r.refresh(ctx, "a")
	require.Len(t, *said, 1, "the same problem, refresh after refresh, is told once")
	assert.Contains(t, (*said)[0], "not delivered: lights")
	r.forget("a")
	r.atStart(ctx, p)
	require.Len(t, *said, 2, "an agent stopped and started again is told it again")
	*said = (*said)[:1]

	require.NoError(t, os.WriteFile(filepath.Join(src, "index.yaml"), []byte("skills: [oops"), 0o600))
	r.refresh(ctx, "a")
	require.Len(t, *said, 2, "a different problem is told")
	assert.Contains(t, (*said)[1], "left as they were")
	assert.Empty(t, *sent, "a frozen agent is sent nothing")
	assert.FileExists(t, filepath.Join(p.Workdir, ".pao", "skills", "shelve.md"), "and keeps what it had")

	require.NoError(t, os.WriteFile(filepath.Join(src, "index.yaml"), []byte("skills:\n  - {name: shelve, file: shelve.md, description: about shelve}\n  - {name: lights, file: shelve.md, description: about lights}\n"), 0o600))
	r.refresh(ctx, "a")
	assert.Len(t, *said, 2, "nothing wrong now: nothing told")
	require.Len(t, *sent, 1)
	assert.Contains(t, (*sent)[0], "(added: lights)", "what the freeze held back arrives once the index reads")

	require.NoError(t, os.WriteFile(filepath.Join(src, "index.yaml"), []byte("skills:\n  - {name: shelve, file: shelve.md, description: about shelve}\n"), 0o600))
	r.refresh(ctx, "a")
	require.Len(t, *said, 3, "the first problem again, after it was gone, is told again")
	assert.Contains(t, (*said)[2], "not delivered: lights")
}

func TestOnlyARunningAgentOfThisNodeIsRefreshed(t *testing.T) {
	o := config.Orchestrator{Skills: skillDir(t, "shelve"), Tags: map[string]config.Bundle{"books": {Skills: []string{"shelve"}}}}
	p := skilled("a", "", "books")
	p.Workdir = t.TempDir()
	reg := registry.New()
	require.NoError(t, reg.Add(p))
	r, _, _ := refresher(o, sourced{}, reg)
	r.refresh(context.Background(), "a")
	assert.NoDirExists(t, filepath.Join(p.Workdir, ".pao"), "stopped: its next start delivers")
	r.refresh(context.Background(), "nobody")

	remote := skilled("b", "", "books")
	remote.Workdir, remote.Node = t.TempDir(), "n2"
	require.NoError(t, reg.Add(remote))
	require.NoError(t, reg.SetState("b", core.Running))
	r.refresh(context.Background(), "b")
	assert.NoDirExists(t, filepath.Join(remote.Workdir, ".pao"), "another node's agent is its node's to deliver to")
}

func TestATagChangeDeliversTheAgentsSkillsAtOnce(t *testing.T) {
	reg := registry.New()
	require.NoError(t, reg.AddTemp(core.Profile{Name: "t", Tags: []string{"books"}}, registry.TempInfo{}))
	var got []string
	a := agentTagger{reg: reg, skills: func(_ context.Context, name string) { got = append(got, name) }}
	_, err := a.ChangeAgentTags(context.Background(), "t", local.TagChangeJSON{Add: []string{"garden"}})
	require.NoError(t, err)
	assert.Equal(t, []string{"t"}, got)
}

func TestTheRunningAgentsAreRefreshedAtEachInterval(t *testing.T) {
	src := skillDir(t, "shelve")
	o := config.Orchestrator{Skills: src, Tags: map[string]config.Bundle{"books": {Skills: []string{"shelve"}}}}
	p := skilled("a", "", "books")
	p.Workdir = t.TempDir()
	var n noticed
	var mu sync.Mutex
	r := newSkillRefresher(skillDeliverer{o: fixed(o), ids: sourced{}}, running(t, p), 5*time.Millisecond, func(context.Context, string) {}, func(ctx context.Context, agent, text string) error {
		mu.Lock()
		defer mu.Unlock()
		return n.notice(ctx, agent, text)
	})
	r.atStart(context.Background(), p)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.run(ctx); close(done) }()
	require.NoError(t, os.WriteFile(filepath.Join(src, "shelve.md"), []byte("# new\n"), 0o600))
	assert.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(n) == 1
	}, 5*time.Second, 5*time.Millisecond)
	cancel()
	<-done
}

func TestSkillChangesNamesEachKind(t *testing.T) {
	assert.Empty(t, skillChanges(map[string]string{"a": "1"}, map[string]string{"a": "1"}, "CLAUDE.md"))
	assert.Equal(t, "Your skills changed (added: c; updated: b; removed: a, d). The list in AGENTS.md is current; read a skill's file again before you use it.",
		skillChanges(map[string]string{"a": "1", "b": "1", "d": "1"}, map[string]string{"b": "2", "c": "1"}, "AGENTS.md"))
}

// TestARunningAgentHearsOfAChangeToASource changes a source under a running
// agent: its copy is updated and it is sent pao's notice, as its backend
// reads it (ADR-0070 point 6).
func TestARunningAgentHearsOfAChangeToASource(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not installed")
	}
	var wd, src string
	n := startNodeWith(t, map[string]string{"bee": ""}, func(dir, _ string, cfg *config.Config) {
		wd = filepath.Join(dir, "bee-wd")
		require.NoError(t, os.MkdirAll(wd, 0o755))
		script := filepath.Join(dir, "listens.sh")
		require.NoError(t, os.WriteFile(script, []byte("#!/bin/bash\necho \"READY>\"\nwhile IFS= read -r line; do printf '%s\\n' \"$line\" >> \"$WD/heard\"; done\n"), 0o700))
		src = skillDir(t, "shelve")
		cfg.Orchestrator.Skills = src
		cfg.Orchestrator.Tags = map[string]config.Bundle{"team": {Skills: []string{"shelve"}}}
		cfg.Profiles[0].Workdir = wd
		cfg.Profiles[0].Instructions = "CLAUDE.md"
		cfg.Profiles[0].Startup.Command = fmt.Sprintf("env WD=%s bash %s", wd, script)
		cfg.Profiles[0].Startup.ReadyTimeout = 10 * time.Second
	}, func(o *Options) { o.SkillsEvery = 20 * time.Millisecond })
	require.NoError(t, n.client.AgentAction(context.Background(), "bee", "start"))
	require.Eventually(t, func() bool {
		_, err := os.Stat(filepath.Join(wd, ".pao", "skills", "shelve.md"))
		return err == nil
	}, 15*time.Second, 20*time.Millisecond)

	require.NoError(t, os.WriteFile(filepath.Join(src, "shelve.md"), []byte("# shelve, revised\n"), 0o600))
	require.Eventually(t, func() bool {
		b, err := os.ReadFile(filepath.Join(wd, "heard"))
		return err == nil && strings.Contains(string(b), "Your skills changed (updated: shelve)")
	}, 15*time.Second, 20*time.Millisecond)
	heard := readFile(t, filepath.Join(wd, "heard"))
	assert.Equal(t, "[pao]: "+config.DefaultNotifyLabel+" Your skills changed (updated: shelve). The list in CLAUDE.md is current; read a skill's file again before you use it.\n", heard, "one notice, labelled, from pao")
	assert.Equal(t, "# shelve, revised\n", readFile(t, filepath.Join(wd, ".pao", "skills", "shelve.md")))
}

// TestATagAddedToARunningAgentBringsItsSkillsAtOnce adds a tag through the
// operator's surface with the interval an hour away: the skill, and the
// notice, can only have come from the change itself.
func TestATagAddedToARunningAgentBringsItsSkillsAtOnce(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not installed")
	}
	no := false
	var wd string
	n := startNodeWith(t, map[string]string{"a": ""}, func(dir, _ string, cfg *config.Config) {
		wd = filepath.Join(dir, "b-wd")
		require.NoError(t, os.MkdirAll(wd, 0o755))
		script := filepath.Join(dir, "listens.sh")
		require.NoError(t, os.WriteFile(script, []byte("#!/bin/bash\necho \"READY>\"\nwhile IFS= read -r line; do printf '%s\\n' \"$line\" >> \"$WD/heard\"; done\n"), 0o700))
		cfg.Orchestrator.Accounts = []config.Account{{Name: "local", Metered: &no}}
		cfg.Orchestrator.ProfilesDir = filepath.Join(dir, "profiles")
		cfg.Orchestrator.AgentsDir = filepath.Join(dir, "agents")
		cfg.Orchestrator.Skills = skillDir(t, "shelve", "water")
		cfg.Orchestrator.Tags = map[string]config.Bundle{"team": {Skills: []string{"shelve"}}, "garden": {Skills: []string{"water"}}}
		require.NoError(t, os.MkdirAll(cfg.Orchestrator.ProfilesDir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(cfg.Orchestrator.ProfilesDir, "listen.yaml"), []byte("backend: claude-code\naccount: local\ninstructions: CLAUDE.md\n"+
			"startup:\n  command: \"env WD="+wd+" bash "+script+"\"\n"+
			"  ready_pattern: READY>\n  ready_timeout: 10s\ntranscript:\n  format: claude-code\n"), 0o600))
	}, func(o *Options) { o.SkillsEvery = time.Hour })
	ctx := context.Background()
	_, err := n.client.CreateProfile(ctx, "name: b\nprofile: listen\nuser: alice\ntags: [team, alice]\nworkdir: "+wd+"\ntranscript:\n  path: "+filepath.Join(n.dir, "transcripts", "b.jsonl")+"\n")
	require.NoError(t, err)
	require.NoError(t, n.client.AgentAction(ctx, "b", "start"))
	require.FileExists(t, filepath.Join(wd, ".pao", "skills", "shelve.md"))

	_, err = n.client.ChangeAgentTags(ctx, "b", local.TagChangeJSON{Add: []string{"garden"}})
	require.NoError(t, err)
	assert.FileExists(t, filepath.Join(wd, ".pao", "skills", "water.md"), "delivered as the change is made")
	require.Eventually(t, func() bool {
		b, err := os.ReadFile(filepath.Join(wd, "heard"))
		return err == nil && strings.Contains(string(b), "Your skills changed (added: water)")
	}, 10*time.Second, 20*time.Millisecond)
}

func TestAnAgentStartingAgainIsSentNoNoticeOfWhatChangedWhileItWasStopped(t *testing.T) {
	src := skillDir(t, "shelve")
	o := config.Orchestrator{Skills: src, Tags: map[string]config.Bundle{"books": {Skills: []string{"shelve"}}}}
	p := skilled("a", "", "books")
	p.Workdir = t.TempDir()
	r, _, sent := refresher(o, sourced{}, running(t, p))
	r.atStart(context.Background(), p)
	require.NoError(t, os.WriteFile(filepath.Join(src, "shelve.md"), []byte("# new\n"), 0o600))
	r.atStart(context.Background(), p)
	assert.Empty(t, *sent, "its new session reads the list fresh")
	assert.Equal(t, "# new\n", readFile(t, filepath.Join(p.Workdir, ".pao", "skills", "shelve.md")))
	r.refresh(context.Background(), "a")
	assert.Empty(t, *sent, "and what it started with is not news later")
}

func TestAStoppedAgentsSkillsStateIsForgotten(t *testing.T) {
	src := skillDir(t, "shelve")
	o := config.Orchestrator{Skills: src, Tags: map[string]config.Bundle{"books": {Skills: []string{"shelve", "lights"}}}}
	p := skilled("a", "", "books")
	p.Workdir = t.TempDir()
	r, _, _ := refresher(o, sourced{}, running(t, p))
	r.atStart(context.Background(), p)
	require.Contains(t, r.last, "a")
	require.Contains(t, r.told, "a")

	f := &followers{seen: map[string]context.CancelFunc{}, forget: r.forget}
	f.Stop("a")
	assert.NotContains(t, r.last, "a", "nothing kept of a stopped or killed agent")
	assert.NotContains(t, r.told, "a")
}

// TestAProblemIsToldAgainAfterTheAgentIsStoppedAndStarted pins the node's
// wiring of forget: a stopped agent's told-once state is dropped, so the same
// problem at its next start is told again.
func TestAProblemIsToldAgainAfterTheAgentIsStoppedAndStarted(t *testing.T) {
	n := startNodeWith(t, map[string]string{"bee": ""}, func(dir, _ string, cfg *config.Config) {
		cfg.Orchestrator.Skills = skillDir(t, "shelve")
		cfg.Orchestrator.Tags = map[string]config.Bundle{"team": {Skills: []string{"shelve", "lights"}}}
		cfg.Profiles[0].Workdir = filepath.Join(dir, "bee-wd")
		require.NoError(t, os.MkdirAll(cfg.Profiles[0].Workdir, 0o755))
		cfg.Profiles[0].Instructions = "CLAUDE.md"
	}, func(o *Options) { o.SkillsEvery = time.Hour })
	ctx := context.Background()
	toldOfLights := func() {
		t.Helper()
		for {
			if m := n.next(t); strings.Contains(m.Text, "not delivered: lights") {
				return
			}
		}
	}
	require.NoError(t, n.client.AgentAction(ctx, "bee", "start"))
	toldOfLights()
	require.NoError(t, n.client.AgentAction(ctx, "bee", "stop"))
	require.NoError(t, n.client.AgentAction(ctx, "bee", "start"))
	toldOfLights()
}

// mountedConfig has a tag mounting a folder read-write with a memory in it,
// and one mounting another read-only at a place of its own.
func mountedConfig() config.Orchestrator {
	return config.Orchestrator{Tags: map[string]config.Bundle{
		"vault": {Mounts: []config.TagMount{{Folder: "/srv/vault", Mode: config.MountReadWrite, Memory: ".memory"}}},
		"ref":   {Mounts: []config.TagMount{{Folder: "/srv/reference", Mode: config.MountReadOnly, At: "docs/ref"}}},
	}}
}

// An agent's instructions file lists its mounted folders, each with its mode,
// and its memory folder, relative to its working directory (#563). At its
// start they are what its tags mount; while it runs, what is mounted in it.
func TestAnAgentsInstructionsListItsMountedFoldersAndMemory(t *testing.T) {
	o := mountedConfig()
	p := skilled("a", "", "vault", "ref")
	p.Workdir = t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(p.Workdir, "CLAUDE.md"), []byte("# Mine\n"), 0o600))
	reg := running(t, p)
	var held []config.Mount
	memory, heldOK := "", false
	var said told
	var n noticed
	r := newSkillRefresher(skillDeliverer{o: fixed(o), ids: sourced{}, held: func(string) ([]config.Mount, string, bool) { return held, memory, heldOK }}, reg, time.Hour, said.tell, n.notice)
	ctx := context.Background()

	r.atStart(ctx, p)
	got := readFile(t, filepath.Join(p.Workdir, "CLAUDE.md"))
	assert.Contains(t, got, "# Mine\n\n<!-- pao:mounts:begin -->")
	assert.Contains(t, got, "- `docs/ref/`: read-only\n- `vault/`: read-write\n")
	assert.Contains(t, got, "Your memory is kept in `vault/.memory/`")
	assert.Empty(t, said)

	held, heldOK = o.Mounts([]string{"ref"}), true
	r.refresh(ctx, "a")
	got = readFile(t, filepath.Join(p.Workdir, "CLAUDE.md"))
	assert.Contains(t, got, "- `docs/ref/`: read-only\n")
	assert.NotContains(t, got, "vault", "taken back from it: not listed")

	held, heldOK = nil, false
	r.refresh(ctx, "a")
	assert.Equal(t, "# Mine\n", readFile(t, filepath.Join(p.Workdir, "CLAUDE.md")), "running with nothing mounted: nothing listed, whatever its tags say")
	assert.Empty(t, n, "a mount listed or not is no skill change")
}

// A mounts block pao cannot write is told, and the skills are delivered.
func TestAMountsBlockThatCannotBeWrittenIsTold(t *testing.T) {
	o := mountedConfig()
	o.Skills = skillDir(t, "shelve")
	o.Tags["books"] = config.Bundle{Skills: []string{"shelve"}}
	d, said := deliverer(o, sourced{})
	p := skilled("a", "", "vault", "books")
	p.Workdir = t.TempDir()
	broken := "# Mine\n<!-- pao:mounts:end -->\n"
	require.NoError(t, os.WriteFile(filepath.Join(p.Workdir, "CLAUDE.md"), []byte(broken), 0o600))
	d.atStart(context.Background(), p)
	require.Len(t, *said, 1)
	assert.Contains(t, (*said)[0], `agent "a": its mounted folders are not listed in CLAUDE.md`)
	assert.FileExists(t, filepath.Join(p.Workdir, ".pao", "skills", "shelve.md"))
}

// A tag taken away through a tag change is no longer listed when the change
// returns: the instructions are written after its folders are taken back.
func TestATagTakenAwayIsNoLongerListedWhenTheChangeReturns(t *testing.T) {
	o := mountedConfig()
	p := skilled("a", "", "ref", "vault")
	p.Workdir = t.TempDir()
	reg := registry.New()
	require.NoError(t, reg.AddTemp(p, registry.TempInfo{}))
	require.NoError(t, reg.SetState(p.Name, core.Running))
	held := o.Mounts(p.Tags)
	var said told
	var n noticed
	r := newSkillRefresher(skillDeliverer{o: fixed(o), ids: sourced{}, held: func(string) ([]config.Mount, string, bool) { return held, "vault/.memory", true }}, reg, time.Hour, said.tell, n.notice)
	ctx := context.Background()
	r.atStart(ctx, p)
	require.Contains(t, readFile(t, filepath.Join(p.Workdir, "CLAUDE.md")), "`docs/ref/`")

	a := agentTagger{reg: reg, skills: r.refresh, unmount: func(_ context.Context, _ string, tags []string) {
		held = o.Mounts(tags) // as the plane takes the folder back
	}}
	_, err := a.ChangeAgentTags(ctx, "a", local.TagChangeJSON{Remove: []string{"ref"}})
	require.NoError(t, err)
	got := readFile(t, filepath.Join(p.Workdir, "CLAUDE.md"))
	assert.NotContains(t, got, "docs/ref", "gone before the change returns")
	assert.Contains(t, got, "- `vault/`: read-write\n")
	assert.Contains(t, got, "Your memory is kept in `vault/.memory/`")
}

func TestSkillsRejectReplacedAssignedHome(t *testing.T) {
	d := skillDeliverer{ids: sourced{}, o: fixed(config.Orchestrator{
		Skills: skillDir(t, "shelve"),
		Tags:   map[string]config.Bundle{"books": {Skills: []string{"shelve"}, Mounts: []config.TagMount{{Folder: t.TempDir(), At: "library"}}}},
	})}
	for _, parent := range []bool{false, true} {
		p := skilled("reader", "alice", "books")
		p.AssignedHome = true
		p.Workdir = filepath.Join(t.TempDir(), "homes", "reader")
		require.NoError(t, checkAssignedHome(p, true))
		path := p.Workdir
		if parent {
			path = filepath.Dir(path)
		}
		require.NoError(t, os.Rename(path, path+".old"))
		target := t.TempDir()
		require.NoError(t, os.Symlink(target, path))
		if parent {
			require.NoError(t, os.Mkdir(p.Workdir, 0700))
		}
		sums, problems := d.deliver(p, true)
		require.Nil(t, sums)
		require.Len(t, problems, 1)
		require.Contains(t, problems[0], "private agent directory")
		entries, err := os.ReadDir(p.Workdir)
		require.NoError(t, err)
		require.Empty(t, entries)
	}
}
