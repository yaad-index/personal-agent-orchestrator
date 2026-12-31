package daemon

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mcpsrv"
	"github.com/yaad-index/personal-agent-orchestrator/internal/nodeadmin"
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
	n := startNodeWith(t, map[string]string{"a": "", "b": ""}, func(_, _ string, cfg *testConfig) {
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
		d, err := gate.Ask(context.Background(), n.gateSock, gate.Call{Token: n.agentToken(agent), Tool: tool, Input: json.RawMessage(input)})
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
	n := startNodeWith(t, map[string]string{"au": "", "sk": ""}, func(_, _ string, cfg *testConfig) {
		for i := range cfg.Profiles {
			cfg.Profiles[i].Mode = map[string]core.Mode{"au": core.ModeAuto, "sk": core.ModeSkip}[cfg.Profiles[i].Name]
		}
	}, confine)
	started(t, n, "au")
	started(t, n, "sk")
	ask := func(agent, command string) gate.Decision {
		in, err := json.Marshal(map[string]string{"command": command})
		require.NoError(t, err)
		d, err := gate.Ask(context.Background(), n.gateSock, gate.Call{Token: n.agentToken(agent), Tool: "Bash", Input: in})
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
	require.NoError(t, reg.AddTemp(core.Profile{Name: "a", Tags: []string{"x"}, Mode: core.ModeAuto}, registry.TempInfo{}))
	require.NoError(t, reg.AddTemp(core.Profile{Name: "b", Tags: []string{"fast"}}, registry.TempInfo{}))
	require.NoError(t, reg.AddTemp(core.Profile{Name: "c"}, registry.TempInfo{}))
	mode := modeOf(reg, fixed(config.Orchestrator{Tags: map[string]config.Bundle{"fast": {Mode: core.ModeAuto}, "slow": {Mode: core.ModeAsk}, "x": {}}}))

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
	require.NoError(t, reg.AddTemp(core.Profile{Name: "own", Tags: []string{"x"}, Mode: core.ModeAuto}, registry.TempInfo{}))
	require.NoError(t, reg.AddTemp(core.Profile{Name: "narrowed", Tags: []string{"fast", "slow", "look", "look2"}, Mode: core.ModeAuto}, registry.TempInfo{}))
	require.NoError(t, reg.AddTemp(core.Profile{Name: "bytag", Tags: []string{"fast"}}, registry.TempInfo{}))
	require.NoError(t, reg.AddTemp(core.Profile{Name: "asks", Tags: []string{"slow"}}, registry.TempInfo{}))
	view := modeView(reg, fixed(config.Orchestrator{Tags: map[string]config.Bundle{"fast": {Mode: core.ModeAuto}, "slow": {Mode: core.ModeAsk}, "look": {Mode: core.ModePlan}, "look2": {Mode: core.ModePlan}, "x": {}}}), func(string) bool { return true })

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

func TestATagCarryingAutoIsNamed(t *testing.T) {
	l := loosens(fixed(config.Orchestrator{Tags: map[string]config.Bundle{"fast": {Mode: core.ModeAuto}, "slow": {Mode: core.ModePlan}}}))
	tag, ok := l([]string{"slow", "fast"})
	assert.True(t, ok)
	assert.Equal(t, "fast", tag)
	l = loosens(fixed(config.Orchestrator{Tags: map[string]config.Bundle{"fast": {Mode: core.ModeSkip}}}))
	_, ok = l([]string{"fast"})
	assert.True(t, ok, "skip too")
	l = loosens(fixed(config.Orchestrator{Tags: map[string]config.Bundle{"fast": {Mode: core.ModeAuto}, "slow": {Mode: core.ModePlan}}}))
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

// TestATemporaryAgentInAutoWorksInItsOwnWorkdirUnasked runs a temporary agent,
// whose workdir is inside pao's state, in auto mode on a real node: a line
// naming its workdir or a directory in it runs unasked, as for an agent whose
// workdir is outside pao's places (issue #426).
func TestATemporaryAgentInAutoWorksInItsOwnWorkdirUnasked(t *testing.T) {
	confine, confines := confining(t)
	if !confines {
		t.Skip("auto is in effect only for a confined session, and this node cannot confine")
	}
	n := startNodeWith(t, map[string]string{"a": ""}, func(dir, script string, cfg *testConfig) {
		cfg.Orchestrator.Tags = map[string]config.Bundle{"temp": {Mode: core.ModeAuto}}
		rdir := filepath.Join(dir, "profiles")
		require.NoError(t, os.MkdirAll(rdir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(rdir, "fake.yaml"), []byte(tempProfileYAML(script, "fake", "READY>", "claude-code")), 0o600))
		cfg.Orchestrator.ProfilesDir = rdir
	}, confine)
	ctx := context.Background()
	_, err := n.client.Spawn(ctx, "fake", "tmp-a", "", "temp")
	require.NoError(t, err)
	wd := filepath.Join(n.stateDir, "temp", "tmp-a")
	require.NoError(t, os.MkdirAll(filepath.Join(wd, "sub"), 0o700))

	a, ok := nodeAgent(t, n, "tmp-a")
	require.True(t, ok)
	require.Equal(t, "auto", a.Mode)
	require.False(t, a.ModeUnconfined)

	for _, c := range []string{"cd sub && make", "make -C sub", "git -C . status", "make -C " + filepath.Join(wd, "sub"), "ls " + wd} {
		in, err := json.Marshal(map[string]string{"command": c})
		require.NoError(t, err)
		d, err := gate.Ask(ctx, n.gateSock, gate.Call{Token: n.agentToken("tmp-a"), Tool: "Bash", Input: in})
		require.NoError(t, err)
		assert.True(t, d.Allow, c)
		assert.Equal(t, gate.ViaMode, d.Via, c)
	}
}

// allowCount is an operator who allows whatever is asked, counting each
// question.
type allowCount struct{ n int }

func (a *allowCount) Ask(context.Context, gate.Request, string) (gate.Answer, error) {
	a.n++
	return gate.Answer{Allow: true}, nil
}

// TestACallOfPaosToolIsDecidedOnceByTheAgentsMode runs an agent's call of a
// yellow and a red pao tool through the gate as the node wires it: first at
// the agent's hook, under its MCP name, then, when that lets it through, as
// pao's own act. The hook leaves the call to pao's judgement, which decides it
// by the agent's mode: skip runs yellow unasked, auto and ask ask about it
// once, and red is asked once in every mode, never twice.
func TestACallOfPaosToolIsDecidedOnceByTheAgentsMode(t *testing.T) {
	hook := action.MCPToolPrefix(mcpsrv.DefaultServerName)
	calls := []struct {
		name, atHook, asAct string
		asks                map[core.Mode]int
	}{
		{"yellow", hook + nodeadmin.KindReadLog, nodeadmin.Action(config.NodeAdmin, nodeadmin.KindReadLog),
			map[core.Mode]int{core.ModeAsk: 1, core.ModeAuto: 1, core.ModeSkip: 0, core.ModePlan: 1}},
		{"red", hook + "spawn_agent", mcpsrv.ActionSpawn,
			map[core.Mode]int{core.ModeAsk: 1, core.ModeAuto: 1, core.ModeSkip: 1, core.ModePlan: 1}},
	}
	for _, c := range calls {
		for mode, want := range c.asks {
			pol, err := gate.LoadPolicy(filepath.Join(t.TempDir(), "policy.json"), mcpsrv.GateRules(mcpsrv.DefaultServerName)...)
			require.NoError(t, err)
			asker := &allowCount{}
			g := &gate.Gate{Policy: pol, Asker: asker, AskTimeout: time.Second, AutoAllow: gate.DefaultAutoAllow(),
				Groups: gate.ShippedGroups(), Mode: func(string) core.Mode { return mode },
				Rejudged: rejudged(mcpsrv.DefaultServerName)}
			ctx := context.Background()

			d := g.Decide(ctx, gate.Request{Agent: "a", Tool: c.atHook, Input: json.RawMessage(`{}`)})
			require.True(t, d.Allow, "%s in %s: passed at the hook", c.name, mode)
			assert.Equal(t, gate.ViaPao, d.Via, "%s in %s", c.name, mode)
			assert.Zero(t, asker.n, "%s in %s: no question at the hook", c.name, mode)

			d = g.Decide(ctx, gate.Request{Agent: "a", Tool: c.asAct, Input: json.RawMessage(`{}`)})
			assert.True(t, d.Allow, "%s in %s", c.name, mode)
			assert.Equal(t, want, asker.n, "%s in %s: questions in all", c.name, mode)
			if want == 0 {
				assert.Equal(t, gate.ViaMode, d.Via, "%s in %s: run by the mode", c.name, mode)
			} else {
				assert.Equal(t, "operator", d.Via, "%s in %s", c.name, mode)
			}
		}
	}
}

// TestARedGroupOnTheHookNameOfPaosToolIsAskedOnce runs a call of a yellow pao
// tool that a red danger group names by its hook name through the gate as the
// node wires it, in skip mode: the hook asks about it, as the group is red, and
// pao's own act, which the group does not name, runs unasked, so the operator
// is asked exactly once.
func TestARedGroupOnTheHookNameOfPaosToolIsAskedOnce(t *testing.T) {
	hook := action.MCPToolPrefix(mcpsrv.DefaultServerName)
	atHook := hook + nodeadmin.KindReadLog
	pol, err := gate.LoadPolicy(filepath.Join(t.TempDir(), "policy.json"), mcpsrv.GateRules(mcpsrv.DefaultServerName)...)
	require.NoError(t, err)
	asker := &allowCount{}
	g := &gate.Gate{Policy: pol, Asker: asker, AskTimeout: time.Second, AutoAllow: gate.DefaultAutoAllow(),
		Groups: gate.WithGroups([]gate.Group{{Name: "t-red", Level: gate.Red, Tools: []string{atHook}}}),
		Mode:   func(string) core.Mode { return core.ModeSkip }, Rejudged: rejudged(mcpsrv.DefaultServerName)}
	ctx := context.Background()

	d := g.Decide(ctx, gate.Request{Agent: "a", Tool: atHook, Input: json.RawMessage(`{}`)})
	require.True(t, d.Allow)
	assert.Equal(t, "operator", d.Via, "the red group binds at the hook")
	assert.Equal(t, 1, asker.n)

	d = g.Decide(ctx, gate.Request{Agent: "a", Tool: nodeadmin.Action(config.NodeAdmin, nodeadmin.KindReadLog), Input: json.RawMessage(`{}`)})
	assert.True(t, d.Allow)
	assert.Equal(t, gate.ViaMode, d.Via, "pao's own act runs by the mode")
	assert.Equal(t, 1, asker.n, "asked exactly once in all")
}
