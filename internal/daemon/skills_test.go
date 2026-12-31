package daemon

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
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

func TestSkillsAreCheckedAgainstLaunchTags(t *testing.T) {
	o := config.Orchestrator{Skills: skillDir(t, "shelve"), Tags: map[string]config.Bundle{"books": {Skills: []string{"shelve"}}}}
	p := core.Profile{Tags: []string{"books"}, Instructions: "CLAUDE.md"}
	require.NoError(t, o.CheckSkillNames(p, ""))
	o.Tags["books"] = config.Bundle{Skills: []string{"lights"}}
	assert.ErrorContains(t, o.CheckSkillNames(p, ""), "lights")
	p.Instructions = ""
	assert.ErrorContains(t, o.CheckSkillsDelivered(p), "names no instructions file")
}

func TestASpawnWhoseTagsCarrySkillsNeedsAnInstructionsFile(t *testing.T) {
	o := config.Orchestrator{Skills: skillDir(t, "shelve"), Tags: map[string]config.Bundle{"books": {Skills: []string{"shelve"}}}}
	check := compiledBackends().tempProfileCheck(fixed(o))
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
	n := startNodeWith(t, map[string]string{"bee": ""}, func(dir, _ string, cfg *testConfig) {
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
	require.NoError(t, reg.AddTemp(p, registry.TempInfo{}))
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
	require.NoError(t, reg.AddTemp(p, registry.TempInfo{}))
	r, _, _ := refresher(o, sourced{}, reg)
	r.refresh(context.Background(), "a")
	assert.NoDirExists(t, filepath.Join(p.Workdir, ".pao"), "stopped: its next start delivers")
	r.refresh(context.Background(), "nobody")

}

func TestATagChangeDeliversTheAgentsSkillsAtOnce(t *testing.T) {
	reg := registry.New()
	require.NoError(t, reg.AddTemp(core.Profile{Name: "t", Tags: []string{"books"}}, registry.TempInfo{}))
	var got []string
	a := agentTagger{reg: reg, skills: func(_ context.Context, name string) { got = append(got, name) }}
	_, err := a.ChangeAgentTags(context.Background(), "t", apitypes.TagChangeJSON{Add: []string{"garden"}})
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
	n := startNodeWith(t, map[string]string{"bee": ""}, func(dir, _ string, cfg *testConfig) {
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
	n := startNodeWith(t, map[string]string{"a": ""}, func(dir, _ string, cfg *testConfig) {
		script := filepath.Join(dir, "listens.sh")
		require.NoError(t, os.WriteFile(script, []byte("#!/bin/bash\necho \"READY>\"\nwhile IFS= read -r line; do printf '%s\\n' \"$line\" >> \"$WD/heard\"; done\n"), 0o700))
		cfg.Orchestrator.Accounts = []config.Account{{Name: "local", Metered: &no}}
		cfg.Orchestrator.ProfilesDir = filepath.Join(dir, "profiles")
		cfg.Orchestrator.Skills = skillDir(t, "shelve", "water")
		cfg.Orchestrator.Tags = map[string]config.Bundle{"team": {Skills: []string{"shelve"}}, "garden": {Skills: []string{"water"}}}
		require.NoError(t, os.MkdirAll(cfg.Orchestrator.ProfilesDir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(cfg.Orchestrator.ProfilesDir, "listen.yaml"), []byte("backend: claude-code\naccount: local\ninstructions: CLAUDE.md\n"+
			"startup:\n  command: \"env WD={workdir} bash "+script+"\"\n"+
			"  ready_pattern: READY>\n  ready_timeout: 10s\ntranscript:\n  format: claude-code\nworkdir:\n  files:\n    README.md: hello\n"), 0o600))
	}, func(o *Options) { o.SkillsEvery = time.Hour })
	ctx := context.Background()
	_, err := n.client.Spawn(ctx, "listen", "b", "", "team")
	require.NoError(t, err)
	wd := filepath.Join(n.stateDir, "temp", "b")
	require.FileExists(t, filepath.Join(wd, ".pao", "skills", "shelve.md"))

	_, err = n.client.ChangeAgentTags(ctx, "b", apitypes.TagChangeJSON{Add: []string{"garden"}})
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
	n := startNodeWith(t, map[string]string{"bee": ""}, func(dir, _ string, cfg *testConfig) {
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

// A tag taken away through a tag change leaves its folder mounted until the
// agent's next start, so the instructions still list it (ADR-0144).
func TestATagTakenAwayStaysListedUntilTheRestart(t *testing.T) {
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

	a := agentTagger{reg: reg, skills: r.refresh}
	_, err := a.ChangeAgentTags(ctx, "a", apitypes.TagChangeJSON{Remove: []string{"ref"}})
	require.NoError(t, err)
	got := readFile(t, filepath.Join(p.Workdir, "CLAUDE.md"))
	assert.Contains(t, got, "`docs/ref/`", "still mounted until its next start")
	assert.Contains(t, got, "- `vault/`: read-write\n")
	assert.Contains(t, got, "Your memory is kept in `vault/.memory/`")
}

func TestSkillFolderFollowsUserLookupAndKeepsATagMountWithOneWarning(t *testing.T) {
	src := skillDir(t, "voice")
	folder := filepath.Join(src, "tools")
	require.NoError(t, os.Mkdir(folder, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(src, "index.yaml"), []byte("skills: [{name: voice, file: voice.md, description: speak, folder: tools}]"), 0600))
	o := config.Orchestrator{Skills: skillDir(t, "voice"), Tags: map[string]config.Bundle{"talk": {Skills: []string{"voice"}}}}
	p := skilled("a", "u", "talk")
	p.Workdir = t.TempDir()
	r, told := deliverer(o, sourced{"u": src})
	assert.Equal(t, []config.Mount{{At: "voice", Folder: folder, SkillFolder: true, Tags: []string{"talk"}}}, r.d.mounts(p))
	r.atStart(t.Context(), p)
	assert.Contains(t, readFile(t, filepath.Join(p.Workdir, p.Instructions)), ".pao/skills/voice.md, voice/")
	assert.Empty(t, *told)
	o.Tags["legacy"] = config.Bundle{Mounts: []config.TagMount{{At: "voice", Folder: t.TempDir(), Mode: config.MountReadWrite}}}
	p.Tags = append(p.Tags, "legacy")
	assert.Equal(t, o.Mounts(p.Tags), r.d.mounts(p))
	r.atStart(t.Context(), p)
	r.atStart(t.Context(), p)
	require.Len(t, *told, 1)
	assert.Contains(t, (*told)[0], "keeping the tag mount at voice/")
}

func TestSkillMountPaths(t *testing.T) {
	for _, mode := range []string{"confined", "unconfined"} {
		t.Run(mode, func(t *testing.T) {
			src := skillDir(t, "voice")
			folder := filepath.Join(src, "tools")
			require.NoError(t, os.Mkdir(folder, 0700))
			require.NoError(t, os.WriteFile(filepath.Join(src, "index.yaml"), []byte("skills: [{name: voice, file: voice.md, description: speak, folder: tools}]"), 0600))
			file := filepath.Join(src, "voice.md")
			require.NoError(t, os.WriteFile(file, []byte("Run ${mount:voice}/voice-tts.sh $HOME"), 0600))
			o := config.Orchestrator{Skills: src, Tags: map[string]config.Bundle{"talk": {Skills: []string{"voice"}}}}
			p := skilled("a", "", "talk")
			p.Workdir = t.TempDir()
			var reports told
			told := &reports
			var n noticed
			r := newSkillRefresher(skillDeliverer{o: fixed(o), ids: sourced{}, unconfined: mode == "unconfined"}, registry.New(), time.Hour, told.tell, n.notice)
			at := filepath.Join(p.Workdir, "voice")
			if r.d.unconfined {
				at = folder
			}
			r.atStart(t.Context(), p)
			dest := filepath.Join(p.Workdir, ".pao/skills/voice.md")
			want := "Run " + at + "/voice-tts.sh $HOME"
			require.Equal(t, want, readFile(t, dest))
			assert.Empty(t, *told)
			require.NoError(t, os.WriteFile(file, []byte("Changed ${mount:voice}"), 0600))
			view := agentSkillsView(p, true, r)
			assert.True(t, view.Pending)
			assert.Equal(t, want, view.DeliveredText["voice"])
			r.apply(t.Context(), p, true)
			assert.Equal(t, "Changed "+at, readFile(t, dest))
			assert.False(t, agentSkillsView(p, true, r).Pending)
			require.NoError(t, os.WriteFile(file, []byte("${mount:absent}"), 0600))
			r.apply(t.Context(), p, true)
			assert.NoFileExists(t, dest)
			require.Len(t, *told, 1)
			assert.Contains(t, (*told)[0], `skill "voice" was not delivered: unknown mount "absent"`)
			assert.Empty(t, agentSkillsView(p, true, r).Delivered)
		})
	}
}
