package daemon

import (
	"context"
	"encoding/json"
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

// TestAConfinedAgentsShellRunsUnasked runs auto and skip agents on a real
// node: a line pao cannot resolve runs, auto refuses the deny-list, skip does
// not, and neither raises privilege (ADR-0104 points 2 to 4).
func TestAConfinedAgentsShellRunsUnasked(t *testing.T) {
	confine, confines := confining(t)
	if !confines {
		t.Skip("auto and skip are in effect only for a confined session, and this node cannot confine")
	}
	n := startNodeWith(t, map[string]string{"au": "", "sk": ""}, func(_, _ string, cfg *config.Config) {
		for i := range cfg.Profiles {
			cfg.Profiles[i].Mode = map[string]core.Mode{"au": core.ModeAuto, "sk": core.ModeSkip}[cfg.Profiles[i].Name]
		}
	}, confine)
	started(t, n, "au")
	started(t, n, "sk")
	ask := func(agent, command string) gate.Decision {
		in, err := json.Marshal(map[string]string{"command": command})
		require.NoError(t, err)
		d, err := gate.Ask(context.Background(), n.gateSock, gate.Request{Agent: agent, Tool: "Bash", Input: in})
		require.NoError(t, err)
		return d
	}

	for _, agent := range []string{"au", "sk"} {
		for _, c := range []string{"python3 -I tool.py", "make -C ..", `eval "$X"`} {
			d := ask(agent, c)
			assert.True(t, d.Allow, agent+": "+c)
			assert.Equal(t, gate.ViaMode, d.Via, agent+": "+c)
		}
		for _, c := range []string{"sudo make install", "dd if=/dev/zero of=/dev/sda", "rm -rf /srv"} {
			d := ask(agent, c)
			assert.False(t, d.Allow, agent+": "+c)
			assert.NotEqual(t, gate.ViaMode, d.Via, agent+": red, pao's own set, is asked in every mode: "+c)
		}
	}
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

func TestOnlyACallOfPaosOwnToolAtTheHookIsRejudged(t *testing.T) {
	re := rejudged("pao")
	assert.True(t, re("mcp__pao__send_message"), "the agent's call of pao's tool, judged again as pao's act")
	assert.False(t, re("Write"))
	assert.False(t, re("mcp__other__tool"))
	assert.False(t, re("pao.ha__turn_on"))
	assert.False(t, re("pao.exec"))
}

func TestLevelsAreTheNodesOnTopOfPaosOwn(t *testing.T) {
	l := levelsOf(config.Gate{
		AutoFloor: config.LevelSet{Tools: []string{"WebSearch"}, Commands: []string{"curl"}},
		Levels:    config.Levels{Yellow: config.LevelSet{Tools: []string{"pao.notes__*"}, Commands: []string{"make"}}, Red: config.LevelSet{Commands: []string{"terraform"}}},
	})
	for _, c := range append([]string{"curl", "terraform"}, gate.DefaultRedCommands...) {
		assert.True(t, l.Red.Commands[c], c)
	}
	for _, tool := range append([]string{"WebSearch"}, gate.DefaultRedTools...) {
		assert.True(t, l.Red.Tools[tool], tool)
	}
	assert.True(t, l.Yellow.Commands["make"])
	assert.True(t, l.Yellow.Tools["pao.notes__*"])
	for _, tool := range gate.DefaultYellowTools {
		assert.True(t, l.Yellow.Tools[tool], tool)
	}
	assert.False(t, gate.DefaultLevels().Red.Commands["terraform"], "a node's additions are its own")
}

func TestATagCarryingAutoIsNamed(t *testing.T) {
	l := loosens(map[string]config.Bundle{"fast": {Mode: core.ModeAuto}, "slow": {Mode: core.ModePlan}})
	tag, ok := l([]string{"slow", "fast"})
	assert.True(t, ok)
	assert.Equal(t, "fast", tag)
	l = loosens(map[string]config.Bundle{"fast": {Mode: core.ModeSkip}})
	_, ok = l([]string{"fast"})
	assert.True(t, ok, "skip too")
	l = loosens(map[string]config.Bundle{"fast": {Mode: core.ModeAuto}, "slow": {Mode: core.ModePlan}})
	_, ok = l([]string{"slow", "other"})
	assert.False(t, ok, "a tag that narrows is not")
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
