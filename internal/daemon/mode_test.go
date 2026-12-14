package daemon

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

// TestAnAgentsModeDecidesWhatNothingElseDid runs ADR-0094 on a real node: an
// agent whose file sets auto runs its own uncovered action unasked, its
// fences still binding, and one that also carries a plan tag is held to the
// narrower mode. The node lists each agent's mode. Auto is in effect only for
// a session started confined (ADR-0097 point 4): where the node cannot
// confine, the agent is asked, and is shown so.
func TestAnAgentsModeDecidesWhatNothingElseDid(t *testing.T) {
	confine, confines := confining(t)
	n := startNodeWith(t, map[string]string{"a": "", "b": ""}, func(_, _ string, cfg *config.Config) {
		cfg.Orchestrator.Tags = map[string]config.Bundle{"look-only": {Mode: core.ModePlan}}
		for i := range cfg.Profiles {
			cfg.Profiles[i].Mode = core.ModeAuto
			if cfg.Profiles[i].Name == "b" {
				cfg.Profiles[i].Tags = append(cfg.Profiles[i].Tags, "look-only")
			}
		}
	}, confine)
	started(t, n, "a", "b")
	ask := func(agent, tool, input string) gate.Decision {
		d, err := gate.Ask(context.Background(), n.gateSock, gate.Request{Agent: agent, Tool: tool, Input: json.RawMessage(input)})
		require.NoError(t, err)
		return d
	}

	info, err := n.client.Node(context.Background())
	require.NoError(t, err)
	modes := map[string]string{}
	unconfined := map[string]bool{}
	for _, a := range info.Agents {
		modes[a.Name] = a.Mode
		unconfined[a.Name] = a.ModeUnconfined
	}
	assert.Equal(t, map[string]string{"a": "auto", "b": "plan"}, modes)
	assert.Equal(t, map[string]bool{"a": !confines, "b": false}, unconfined)

	if confines {
		d := ask("a", "Write", `{"file_path":"/tmp/elsewhere/x","content":"y"}`)
		assert.True(t, d.Allow)
		assert.Equal(t, gate.ViaMode, d.Via)
		d = ask("a", "Bash", `{"command":"make build"}`)
		assert.True(t, d.Allow)
		assert.Equal(t, gate.ViaMode, d.Via)
	} else {
		d := ask("a", "Bash", `{"command":"make build"}`)
		assert.False(t, d.Allow, "unconfined, auto asks")
		assert.NotEqual(t, gate.ViaMode, d.Via)
	}

	d := ask("b", "Write", `{"file_path":"/tmp/elsewhere/x","content":"y"}`)
	assert.False(t, d.Allow, "a plan tag narrows an auto file")
	assert.Equal(t, gate.ViaMode, d.Via)
	d = ask("b", "Read", `{"file_path":"/etc/hostname"}`)
	assert.True(t, d.Allow, "plan reads")
}

// TestAnAutoAgentWhoseWorkdirIsInPaosStateWorksInItUnasked runs a temporary
// agent's case on a real node: its workdir is inside pao's state, and auto
// mode lets it name its workdir and the directories in it, while pao's state
// beside them is still asked about.
func TestAnAutoAgentWhoseWorkdirIsInPaosStateWorksInItUnasked(t *testing.T) {
	confine, confines := confining(t)
	if !confines {
		t.Skip("auto mode is in effect only for a confined session, and this node cannot confine")
	}
	var state string
	n := startNodeWith(t, map[string]string{"t": ""}, func(_, _ string, cfg *config.Config) {
		state = cfg.Orchestrator.StateDir
		wd := filepath.Join(state, "temp", "t")
		require.NoError(t, os.MkdirAll(filepath.Join(wd, "sub"), 0o700))
		for i := range cfg.Profiles {
			cfg.Profiles[i].Mode = core.ModeAuto
			cfg.Profiles[i].Workdir = wd
		}
	}, confine)
	started(t, n, "t")
	ask := func(command string) gate.Decision {
		in, err := json.Marshal(map[string]string{"command": command})
		require.NoError(t, err)
		d, err := gate.Ask(context.Background(), n.gateSock, gate.Request{Agent: "t", Tool: "Bash", Input: in})
		require.NoError(t, err)
		return d
	}

	for _, c := range []string{"cd sub && make build", "make -C sub", "make -C .", "touch sub/new"} {
		d := ask(c)
		assert.True(t, d.Allow, c)
		assert.Equal(t, gate.ViaMode, d.Via, c)
	}
	d := ask("make -C ..")
	assert.False(t, d.Allow, "pao's state beside its workdir is still asked about")
	assert.Contains(t, d.Reason, "one of pao's own places")
	assert.False(t, ask("touch "+filepath.Join(state, "policy.json")).Allow)
}

func TestModeOfIsTheNarrowestOfTheAgentsFileAndItsTagsNow(t *testing.T) {
	reg := registry.New()
	require.NoError(t, reg.Add(core.Profile{Name: "a", Tags: []string{"x"}, Mode: core.ModeAuto}))
	require.NoError(t, reg.Add(core.Profile{Name: "b", Tags: []string{"fast"}}))
	require.NoError(t, reg.Add(core.Profile{Name: "c"}))
	mode := modeOf(reg, map[string]config.Bundle{"fast": {Mode: core.ModeAuto}, "slow": {Mode: core.ModeAsk}, "x": {}})

	assert.Equal(t, core.ModeAuto, mode("a"))
	assert.Equal(t, core.ModeAuto, mode("b"), "a tag carries it")
	assert.Equal(t, core.ModeAsk, mode("c"), "none set asks")
	assert.Equal(t, core.ModeAsk, mode("nobody"))
	_, err := reg.SetTags("a", []string{"x", "slow"})
	require.NoError(t, err)
	assert.Equal(t, core.ModeAsk, mode("a"), "read afresh: a tag added narrows it")
}

func TestModeViewNamesTheTagsTheModeInEffectIsTakenFrom(t *testing.T) {
	reg := registry.New()
	require.NoError(t, reg.Add(core.Profile{Name: "own", Tags: []string{"x"}, Mode: core.ModeAuto}))
	require.NoError(t, reg.Add(core.Profile{Name: "narrowed", Tags: []string{"fast", "slow", "look", "look2"}, Mode: core.ModeAuto}))
	require.NoError(t, reg.Add(core.Profile{Name: "bytag", Tags: []string{"fast"}}))
	require.NoError(t, reg.Add(core.Profile{Name: "asks", Tags: []string{"slow"}}))
	view := modeView(reg, map[string]config.Bundle{"fast": {Mode: core.ModeAuto}, "slow": {Mode: core.ModeAsk}, "look": {Mode: core.ModePlan}, "look2": {Mode: core.ModePlan}, "x": {}}, func(string) bool { return true })

	for agent, want := range map[string]local.AgentModeJSON{
		"own":      {Set: "auto", Mode: "auto"},
		"narrowed": {Set: "auto", Mode: "plan", From: []string{"look", "look2"}},
		"bytag":    {Mode: "auto", From: []string{"fast"}},
		"asks":     {Mode: "ask"},
	} {
		got, ok := view(agent)
		assert.True(t, ok)
		assert.Equal(t, want, got, agent)
	}
	_, ok := view("nobody")
	assert.False(t, ok)
}

func TestOnlyTheAgentsOwnToolsAreLocal(t *testing.T) {
	local := localTool("pao")
	assert.True(t, local("Write"))
	assert.True(t, local("mcp__other__tool"))
	assert.False(t, local("mcp__pao__send_message"), "the agent's call of pao's tool, judged again as pao's act")
	assert.False(t, local("pao.ha__turn_on"))
	assert.False(t, local("pao.exec"))
}

func TestATagCarryingAutoIsNamed(t *testing.T) {
	l := loosens(map[string]config.Bundle{"fast": {Mode: core.ModeAuto}, "slow": {Mode: core.ModePlan}})
	tag, ok := l([]string{"slow", "fast"})
	assert.True(t, ok)
	assert.Equal(t, "fast", tag)
	_, ok = l([]string{"slow", "other"})
	assert.False(t, ok, "a tag that narrows is not")
}

func TestPaosPlacesAreNamedFromTheWorkdirAndRealPaths(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	wd := filepath.Join(dir, "work")
	own := filepath.Join(state, "temp", "a")
	for _, d := range []string{state, wd, own} {
		require.NoError(t, os.MkdirAll(d, 0o700))
	}
	require.NoError(t, os.Symlink(state, filepath.Join(wd, "s")))
	reg := registry.New()
	require.NoError(t, reg.Add(core.Profile{Name: "a", Workdir: wd}))
	require.NoError(t, reg.Add(core.Profile{Name: "t", Workdir: own}))
	require.NoError(t, reg.Add(core.Profile{Name: "nowd"}))
	o := ownedFiles{roots: agentRoots(reg, ""), fences: func() []string { return []string{state} },
		workdir: func(agent string) string { p, _, _ := reg.Lookup(agent); return p.Workdir }}

	assert.True(t, o.Paos("a", filepath.Join(state, "policy.json")))
	assert.True(t, o.Paos("a", state))
	assert.True(t, o.Paos("a", "../state/policy.json"), "relative, from its workdir")
	assert.True(t, o.Paos("a", "s/policy.json"), "through a link")
	assert.False(t, o.Paos("a", "build/out.o"))
	assert.False(t, o.Paos("a", "/tmp/x"))
	assert.False(t, o.Paos("t", filepath.Join(own, "x")), "a temporary agent's own files inside pao's state")
	assert.True(t, o.Paos("t", filepath.Join(state, "temp", "other", "x")), "not another's")
	require.NoError(t, os.MkdirAll(filepath.Join(own, "sub"), 0o700))
	assert.False(t, o.Paos("t", own), "its workdir itself")
	assert.False(t, o.Paos("t", "."), "its workdir, named relatively")
	assert.False(t, o.Paos("t", "sub"), "a directory in its workdir")
	assert.False(t, o.Paos("t", "sub/new"), "a file not made yet")
	assert.True(t, o.Paos("t", ".."), "the directory around its workdir")
	assert.True(t, o.Paos("t", filepath.Join(state, "temp")))
	require.NoError(t, reg.Add(core.Profile{Name: "is", Workdir: state}))
	require.NoError(t, reg.Add(core.Profile{Name: "holds", Workdir: dir}))
	assert.True(t, o.Paos("is", "x"), "a workdir that is one of pao's places is not the agent's there")
	assert.True(t, o.Paos("holds", "state/policy.json"), "nor is one of pao's places inside its workdir")
	assert.True(t, o.Paos("nowd", "x"), "a relative path with no workdir to take it from is asked")
}

// What a backend keeps in a workdir, its settings among them, and .git are
// pao's places for the floor (ADR-0097 point 2): a setting there can turn the
// gate hook off, and a hook or configuration in .git runs in whatever else
// works in the directory.
func TestAWorkdirsBackendSettingsAndGitArePaosPlaces(t *testing.T) {
	dir := t.TempDir()
	wd := filepath.Join(dir, "work")
	for _, d := range []string{".claude", ".git/hooks", "src/.claude"} {
		require.NoError(t, os.MkdirAll(filepath.Join(wd, d), 0o700))
	}
	require.NoError(t, os.Symlink(".claude", filepath.Join(wd, "cfg")))
	reg := registry.New()
	require.NoError(t, reg.Add(core.Profile{Name: "a", Workdir: wd}))
	o := ownedFiles{roots: agentRoots(reg, ""), kept: []string{".claude"}, fences: func() []string { return nil },
		workdir: func(agent string) string { p, _, _ := reg.Lookup(agent); return p.Workdir }}

	for _, p := range []string{".claude", ".claude/settings.local.json", filepath.Join(wd, ".claude", "settings.json"),
		"cfg/settings.json", ".git", ".git/hooks/pre-commit", ".git/config", "src/../.git/config"} {
		assert.True(t, o.Paos("a", p), p)
	}
	for _, p := range []string{"src/x.go", "src/.claude/notes.md", ".gitignore", ".claude-notes", "."} {
		assert.False(t, o.Paos("a", p), p)
	}
}

// A relative workdir is not one, whatever it resolves to from the daemon's own
// directory: it exempts nothing inside pao's places from the floor.
func TestARelativeWorkdirExemptsNothingInPaosPlaces(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	inState := filepath.Join(state, "temp", "x")
	require.NoError(t, os.MkdirAll(inState, 0o700))
	require.NoError(t, os.Symlink(inState, filepath.Join(dir, "link")))
	t.Chdir(dir)
	reg := registry.New()
	require.NoError(t, reg.Add(core.Profile{Name: "rel", Workdir: "link"}))
	o := ownedFiles{roots: agentRoots(reg, ""), fences: func() []string { return []string{state} },
		workdir: func(agent string) string { p, _, _ := reg.Lookup(agent); return p.Workdir }}

	assert.True(t, o.Paos("rel", filepath.Join(inState, "f")))
	assert.True(t, o.Paos("rel", "f"), "nor is a relative path taken from it")
}

// started starts each agent with a first message, and waits for its answer: a
// session's confinement, and so its mode in effect, is fixed when it starts.
func started(t *testing.T, n *node, agents ...string) {
	t.Helper()
	for _, a := range agents {
		_, err := n.client.Post(context.Background(), "human", "hi "+a, "name", a)
		require.NoError(t, err)
	}
	waiting := map[string]bool{}
	for _, a := range agents {
		waiting["echo: [human]: hi "+a] = true
	}
	for len(waiting) > 0 {
		delete(waiting, n.next(t).Text)
	}
}
