package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

func memoryTags() map[string]config.Bundle {
	return map[string]config.Bundle{
		"m1":    {Mounts: []config.TagMount{{Folder: "/srv/m1", Mode: config.MountReadWrite, Memory: "mem"}}},
		"m2":    {Mounts: []config.TagMount{{Folder: "/srv/m2", Mode: config.MountReadWrite, Memory: "mem"}}},
		"alice": {Mounts: []config.TagMount{{Folder: "/srv/alice", Mode: config.MountReadWrite, Memory: "."}}},
		"data":  {Mounts: []config.TagMount{{Folder: "/srv/data", Mode: config.MountReadWrite}}},
	}
}

// A runtime tag change that would give an agent a second memory folder is
// refused with the reason, and nothing of it is kept (ADR-0116 point 4).
func TestATagAddedThatGivesASecondMemoryFolderIsRefused(t *testing.T) {
	reg := registry.New()
	require.NoError(t, reg.AddTemp(core.Profile{Name: "t", Tags: []string{"m1"}}, registry.TempInfo{}))
	o := config.Orchestrator{Tags: memoryTags()}
	var kept [][]string
	a := agentTagger{reg: reg, memory: o.MemoryFolder, retag: func(_ string, tags []string) error { kept = append(kept, tags); return nil }}
	_, err := a.ChangeAgentTags(context.Background(), "t", local.TagChangeJSON{Add: []string{"m2"}})
	require.Error(t, err)
	assert.True(t, errors.Is(err, local.ErrBadRequest), "%v", err)
	assert.ErrorContains(t, err, `agent "t": tags m1, m2 each name a memory folder`)
	p, _, _ := reg.Lookup("t")
	assert.Equal(t, []string{"m1"}, p.Tags)
	assert.Empty(t, kept, "nothing written")

	after, err := a.ChangeAgentTags(context.Background(), "t", local.TagChangeJSON{Add: []string{"m2"}, Remove: []string{"m1"}})
	require.NoError(t, err, "one memory folder swapped for another is one")
	assert.Equal(t, []string{"m2"}, after)
}

// An agent that loses the tag giving it its memory folder is restarted; one
// that loses any other tag, or keeps its memory folder, is not (ADR-0116
// point 5).
func TestAnAgentThatLosesItsMemoryFolderIsRestarted(t *testing.T) {
	reg := registry.New()
	require.NoError(t, reg.AddTemp(core.Profile{Name: "t", Tags: []string{"m1", "data", "plain"}}, registry.TempInfo{}))
	o := config.Orchestrator{Tags: memoryTags()}
	var restarted []string
	a := agentTagger{reg: reg, memory: o.MemoryFolder, remember: func(_ context.Context, agent string) { restarted = append(restarted, agent) }}
	ctx := context.Background()
	_, err := a.ChangeAgentTags(ctx, "t", local.TagChangeJSON{Remove: []string{"plain"}})
	require.NoError(t, err)
	_, err = a.ChangeAgentTags(ctx, "t", local.TagChangeJSON{Remove: []string{"data"}})
	require.NoError(t, err)
	assert.Empty(t, restarted, "its memory folder is still mounted")
	_, err = a.ChangeAgentTags(ctx, "t", local.TagChangeJSON{Remove: []string{"m1"}, Add: []string{"m2"}})
	require.NoError(t, err)
	assert.Equal(t, []string{"t"}, restarted, "its memory folder moved")
	_, err = a.ChangeAgentTags(ctx, "t", local.TagChangeJSON{Remove: []string{"m2"}})
	require.NoError(t, err)
	assert.Equal(t, []string{"t", "t"}, restarted, "its memory folder is gone")
	_, err = a.ChangeAgentTags(ctx, "t", local.TagChangeJSON{Add: []string{"m1"}})
	require.NoError(t, err)
	assert.Len(t, restarted, 2, "a memory folder gained is mounted at its next start")
}

// A one-off that loses its memory folder has its run paused, not its session
// restarted; any other agent is restarted, and a restart that fails is told
// (ADR-0116 point 5).
func TestALostMemoryFolderPausesAOneOffAndRestartsAnyOtherAgent(t *testing.T) {
	reg := registry.New()
	require.NoError(t, reg.Add(core.Profile{Name: "conf"}))
	require.NoError(t, reg.AddTemp(core.Profile{Name: "tmp"}, registry.TempInfo{}))
	require.NoError(t, reg.AddTemp(core.Profile{Name: "one"}, registry.TempInfo{OneOff: true}))
	var paused, restarted, told []string
	restartErr := error(nil)
	m := egress.MemoryLoss{Registry: reg,
		Pause: func(_ context.Context, agent, why string) bool {
			paused = append(paused, agent+": "+why)
			return true
		},
		Restart: func(_ context.Context, agent string) error {
			restarted = append(restarted, agent)
			return restartErr
		},
		Tell: func(text string) { told = append(told, text) }}
	ctx := context.Background()
	m.Lost(ctx, "one")
	m.Lost(ctx, "conf")
	m.Lost(ctx, "tmp")
	assert.Equal(t, []string{"one: its agent one no longer carries the tag that gave it its memory folder"}, paused)
	assert.Equal(t, []string{"conf", "tmp"}, restarted)
	assert.Empty(t, told)

	restartErr = errors.New("no tmux")
	m.Lost(ctx, "conf")
	require.Len(t, told, 1)
	assert.Contains(t, told[0], `Agent "conf" lost the tag that gave it its memory folder, and its session could not be restarted (no tmux)`)
}

// A recipe whose tags give two memory folders is refused as it is loaded
// (ADR-0116 point 4).
func TestARecipeWithTwoMemoryFoldersIsRefusedAtLoad(t *testing.T) {
	o := config.Orchestrator{Tags: memoryTags(), RecipesDir: t.TempDir()}
	body := strings.Replace(goodRecipe("two"), "tags: [temp]", "tags: [temp, m1, m2]", 1)
	require.NoError(t, os.WriteFile(filepath.Join(o.RecipesDir, "two.yaml"), []byte(strings.ReplaceAll(body, "@@SCRIPT@@", "/bin/true")), 0o600))
	assert.ErrorContains(t, loadErr(t, o), "tags m1, m2 each name a memory folder")
}

// A spawn whose extra tags would give the agent a second memory folder is
// refused with the reason, and nothing of the agent is left (ADR-0116 point
// 4).
func TestASpawnsExtraTagsMayNotGiveASecondMemoryFolder(t *testing.T) {
	n := startNodeWith(t, map[string]string{"boss": ""}, func(dir, script string, cfg *config.Config) {
		rdir := filepath.Join(dir, "recipes")
		require.NoError(t, os.MkdirAll(rdir, 0o700))
		body := strings.Replace(goodRecipe("fake"), "tags: [temp]", "tags: [temp, m1]", 1)
		require.NoError(t, os.WriteFile(filepath.Join(rdir, "fake.yaml"), []byte(strings.ReplaceAll(body, "@@SCRIPT@@", script)), 0o600))
		cfg.Orchestrator.RecipesDir = rdir
		cfg.Orchestrator.Tags = memoryTags()
		delete(cfg.Orchestrator.Tags, "alice")
	})
	_, err := n.client.Spawn(context.Background(), "fake", "tmp-a", "", "m2")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "tags m1, m2 each name a memory folder")
	_, ok := agentByName(t, n, "tmp-a")
	assert.False(t, ok, "nothing of it is left")
}

// A task whose one-off would carry two memory folders, its recipe's and its
// owner's, waits, its log saying why (ADR-0116 point 4).
func TestATaskWhoseOneOffWouldHoldTwoMemoryFoldersWaits(t *testing.T) {
	no := false
	n := startNodeWith(t, map[string]string{"a": ""}, func(dir, script string, cfg *config.Config) {
		rdir := filepath.Join(dir, "recipes")
		require.NoError(t, os.MkdirAll(rdir, 0o700))
		body := strings.Replace(goodRecipe("fake"), "  backend: claude-code\n", "  backend: claude-code\n  account: local\n", 1)
		body = strings.Replace(body, "tags: [temp]", "tags: [temp, m1]", 1)
		require.NoError(t, os.WriteFile(filepath.Join(rdir, "fake.yaml"), []byte(strings.ReplaceAll(body, "@@SCRIPT@@", script)), 0o600))
		cfg.Orchestrator.RecipesDir = rdir
		cfg.Orchestrator.Accounts = []config.Account{{Name: "local", Metered: &no}}
		cfg.Orchestrator.Tags = memoryTags()
	}, func(o *Options) { o.DispatchEvery = 50 * time.Millisecond })
	ctx := context.Background()
	created, err := n.client.CreateTask(ctx, local.NewTaskJSON{Title: "Scratch work", Description: "Do it.", Done: "Done.", Tags: []string{"temp"}})
	require.NoError(t, err)
	var got local.TaskJSON
	require.Eventually(t, func() bool {
		got, err = n.client.Task(ctx, created.ID)
		if err != nil || len(got.Log) == 0 {
			return false
		}
		return strings.HasPrefix(got.Log[len(got.Log)-1].Text, "waiting: ")
	}, 15*time.Second, 50*time.Millisecond)
	assert.Empty(t, got.Assignee, "it stays undispatched")
	assert.Contains(t, got.Log[len(got.Log)-1].Text, "a one-off from recipe fake could not be started")
	assert.Contains(t, got.Log[len(got.Log)-1].Text, "tags alice, m1 each name a memory folder")
}

// An agent whose tags give it two memory folders does not start, whatever
// formed them (ADR-0116 point 4).
func TestAnAgentWithTwoMemoryFoldersDoesNotStart(t *testing.T) {
	n := startNodeWith(t, map[string]string{"a": ""}, func(_, _ string, cfg *config.Config) {
		cfg.Orchestrator.Tags = memoryTags()
		delete(cfg.Orchestrator.Tags, "alice")
		cfg.Profiles[0].Tags = append(cfg.Profiles[0].Tags, "m1", "m2")
	})
	err := n.client.AgentAction(context.Background(), "a", "start")
	assert.ErrorContains(t, err, `agent "a": tags m1, m2 each name a memory folder`)
}

func TestMemoryLaunch(t *testing.T) {
	p := core.Profile{Workdir: "/agent"}
	var l backend.Launch
	ms := []config.Mount{{At: "project", Folder: "/srv/shared"}}
	require.Error(t, egress.MemoryLaunch(&l, p, ms, "project/notes"))
	ms[0].Write = true
	require.Error(t, egress.MemoryLaunch(&l, p, ms, "project2/notes"))
	require.NoError(t, egress.MemoryLaunch(&l, p, ms, "project/notes"))
	require.Equal(t, "/agent/project/notes", l.Memory)
	require.Equal(t, "/srv/shared/notes", l.MemorySource)
}

func TestCodexRecipeMemory(t *testing.T) {
	o := config.Orchestrator{Tags: memoryTags(), RecipesDir: t.TempDir(), Accounts: []config.Account{{Name: "personal", LoginOwner: "owner", WorkspaceID: "00000000-0000-0000-0000-000000000001"}}}
	const body = `name: reader
account: personal
share_login: true
tags: [data]
profile:
  backend: codex
  inherit: [instructions, mcp, skills, settings]
  tools:
    disable: []
  instructions: AGENTS.md
  startup:
    command: codex -c forced_login_method=chatgpt
    ready_pattern: 'for shortcuts'
    ready_timeout: 120s
  transcript:
    format: codex
workdir:
  git:
    url: https://example.invalid/project.git
    dir: repo
`
	path := filepath.Join(o.RecipesDir, "reader.yaml")
	require.NoError(t, os.WriteFile(path, []byte(body), 0600))
	nb := compiledBackends()
	set, err := nb.loadRecipes(o)
	require.NoError(t, err)
	require.NoError(t, set.Err())
	r, ok := set.Get("reader")
	require.True(t, ok)
	p, err := r.Instantiate("worker", t.TempDir(), func(string, core.Profile) (string, bool) { return "/check/transcript", true })
	require.NoError(t, err)
	p.User = "owner"
	p, err = nb.resolveTranscript(p)
	require.NoError(t, err)
	check := nb.tempProfileCheck(func() config.Orchestrator { return o })
	require.NoError(t, check(p))
	p.Tags = append(p.Tags, "m1")
	require.ErrorContains(t, check(p), "do not support memory mounts")

	require.NoError(t, os.WriteFile(path, []byte(strings.Replace(body, "[data]", "[m1]", 1)), 0600))
	require.ErrorContains(t, loadErr(t, o), "do not support memory mounts")
}

func TestCodexRecipeMemoryRetag(t *testing.T) {
	reg := registry.New()
	p := core.Profile{Name: "worker", Backend: "codex", Provisioned: true, Tags: []string{"data"}}
	require.NoError(t, reg.AddTemp(p, registry.TempInfo{}))
	o := config.Orchestrator{Tags: memoryTags()}
	a := agentTagger{reg: reg, drivers: compiledBackends().Drivers(), memory: o.MemoryFolder, retag: func(string, []string) error { t.Fatal("unexpected write"); return nil }}
	_, err := a.ChangeAgentTags(t.Context(), p.Name, local.TagChangeJSON{Add: []string{"m1"}})
	require.ErrorIs(t, err, local.ErrBadRequest)
	require.ErrorContains(t, err, "do not support memory mounts")
	got, _, _ := reg.Lookup(p.Name)
	assert.Equal(t, p.Tags, got.Tags)
	p.Provisioned = false
	require.NoError(t, a.drivers.CheckMemoryMount(p))
	p.Provisioned = true
	p.Backend = "claude-code"
	require.NoError(t, a.drivers.CheckMemoryMount(p))
}
