package daemon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
)

// TestWhatAnAgentCarriesDependsOnWhetherItIsAOneOff pins ADR-0065 point 8,
// as ADR-0068 point 6 amends it, at the call: a one-off carries its profile's
// tags and its task's, which it was started with, and only while it works the
// task.

// grantsOf is a grant list by subject.
type grantsOf map[string][]access.Grant

func (g grantsOf) Of(s access.Subject) []access.Grant { return g[s.String()] }

func TestWhatAnAgentCarriesDependsOnWhetherItIsAOneOff(t *testing.T) {
	reg := registry.New()
	require.NoError(t, reg.AddTemp(core.Profile{Name: "boss", Tags: []string{"ha", "alice"}}, registry.TempInfo{Created: time.Now(), Profile: "fake"}))
	require.NoError(t, reg.AddTemp(core.Profile{Name: "tmp-a", Tags: []string{"temp", "ha"}}, registry.TempInfo{Created: time.Now(), Profile: "fake"}))
	require.NoError(t, reg.AddTemp(core.Profile{Name: "one", Tags: []string{"temp", "ha", "reports"}}, registry.TempInfo{Created: time.Now(), Profile: "fake", OneOff: true}))
	require.NoError(t, reg.AddTemp(core.Profile{Name: "fresh", Tags: []string{"temp", "ha"}}, registry.TempInfo{Created: time.Now(), Profile: "fake", OneOff: true}))
	runs := map[string]task.Task{"one": {Tags: []string{"reports"}}}
	carries := carriedTags(reg, func(a string) (task.Task, bool) { t, ok := runs[a]; return t, ok })

	assert.Equal(t, []string{"ha", "alice"}, carries("boss"), "an agent carries the tags it was started with")
	assert.Equal(t, []string{"temp", "ha"}, carries("tmp-a"), "whoever launched it")
	assert.Equal(t, []string{"temp", "ha", "reports"}, carries("one"), "the worker's actual tags while it has a task")
	assert.Empty(t, carries("fresh"), "a one-off before its task: nothing")
	assert.Empty(t, carries("ghost"))

	m := access.Matrix{Grants: grantsOf{"operator": {{Subject: access.Operator, Kind: access.ResourceTool, Tag: "ha"}}}, Carries: carries}
	haTool := access.ToolResource("ha__TurnOn", []string{"ha"})
	assert.True(t, m.Allow(access.Agent("boss"), access.CallTool, haTool))
	assert.True(t, m.Allow(access.Agent("one"), access.CallTool, haTool), "the profile's ha, which its owner held to start it")
	assert.False(t, m.Allow(access.Agent("fresh"), access.CallTool, haTool))
	assert.True(t, m.Allow(access.Agent("tmp-a"), access.CallTool, haTool))
	assert.True(t, m.Allow(access.Operator, access.CallTool, haTool), "a person still reaches a tool by grant")
	assert.False(t, m.Allow(access.Operator, access.CallTool, access.ToolResource("x__y", []string{"other"})))
}

func TestAToolGrantToAnAgentReachesNothingOnceTagsConfer(t *testing.T) {
	m := access.Matrix{
		Grants:  grantsOf{"agent:boss": {{Subject: access.Agent("boss"), Kind: access.ResourceTool, Tag: "ha"}, {Subject: access.Agent("boss"), Kind: access.ResourceAgent, Tag: "team"}}},
		Carries: func(string) []string { return nil },
	}
	assert.False(t, m.Allow(access.Agent("boss"), access.CallTool, access.ToolResource("ha__TurnOn", []string{"ha"})), "tools by carried tags only")
	assert.True(t, m.Allow(access.Agent("boss"), access.Route, access.AgentResource("bee", []string{"team"})), "reaching agents stays a grant")
}

func TestANodeWithNoAgentToolGrantIsMarkedConverted(t *testing.T) {
	state := t.TempDir()
	cfg := &config.Config{
		Orchestrator: config.Orchestrator{StateDir: state, ProfilesDir: filepath.Join(state, "profiles"),
			Tags: map[string]config.Bundle{"ha": {Tools: []string{"ha__TurnOn"}}}},
	}
	require.NoError(t, conferralGate(cfg), "no grant to convert")
	_, statErr := os.Stat(filepath.Join(state, config.ConferralMarker))
	require.NoError(t, statErr, "the node is marked converted")

	require.NoError(t, os.WriteFile(filepath.Join(state, grantsFile), []byte(`{"version":1,"grants":[{"subject":"agent:boss","kind":"tool","tag":"ha"}]}`), 0o600))
	assert.NoError(t, conferralGate(cfg), "once converted, nothing is checked again")
}

func TestANodeWithAnAgentsToolGrantDoesNotStartUnconverted(t *testing.T) {
	state := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(state, grantsFile), []byte(`{"version":1,"grants":[{"subject":"agent:boss","kind":"tool","tag":"ha"}]}`), 0o600))
	cfg := &config.Config{
		Orchestrator: config.Orchestrator{StateDir: state, ProfilesDir: filepath.Join(state, "profiles")},
	}
	err := conferralGate(cfg)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "agent:boss reaches tag ha")
	assert.Contains(t, err.Error(), "complete tag conversion")
	_, statErr := os.Stat(filepath.Join(state, config.ConferralMarker))
	assert.True(t, os.IsNotExist(statErr), "nothing is taken as done")
}

func TestAOneOffReachesOnlyWhatItsTasksTagsCarry(t *testing.T) {
	url, _ := searchUpstream(t, "upstream-secret")
	t.Setenv(upstreamCredEnv, "upstream-secret")
	no := false
	n := startNodeWith(t, map[string]string{"a": ""}, func(dir, script string, cfg *testConfig) {
		rdir := filepath.Join(dir, "profiles")
		require.NoError(t, os.MkdirAll(rdir, 0o700))
		for _, name := range []string{"bare", "fake"} {
			body := strings.Replace(goodProfileYAML(name), "backend: claude-code\n", "backend: claude-code\naccount: local\n", 1)
			require.NoError(t, os.WriteFile(filepath.Join(rdir, name+".yaml"), []byte(strings.ReplaceAll(body, "@@SCRIPT@@", script)), 0o600))
		}
		cfg.Orchestrator.ProfilesDir = rdir
		cfg.Orchestrator.Accounts = []config.Account{{Name: "local", Metered: &no}}
		cfg.Orchestrator.MCPUpstreams = []config.MCPUpstream{{
			Name: "search", URL: url, CredentialEnv: upstreamCredEnv,
			Tools: map[string]config.UpstreamTool{"query": {Tags: []string{"ha"}, Risk: gate.RiskRead}},
		}}
		cfg.Orchestrator.Tags = map[string]config.Bundle{"ha": {Tools: []string{"search__query"}}}
	}, func(o *Options) { o.DispatchEvery = 50 * time.Millisecond })
	ctx := context.Background()
	_, err := n.client.AddGrant(ctx, apitypes.GrantJSON{Subject: "operator", Kind: "agent", Tag: "ha"})
	require.NoError(t, err)

	oneOffFor := func(profile string, tags ...string) string {
		created, err := n.client.CreateTask(ctx, apitypes.NewTaskJSON{Profile: profile, Title: "Look", Description: "Look it up.", Done: "Looked.", Tags: tags})
		require.NoError(t, err)
		var got apitypes.TaskJSON
		require.Eventually(t, func() bool {
			got, err = n.client.Task(ctx, created.ID)
			return err == nil && got.Assignee != ""
		}, 15*time.Second, 50*time.Millisecond)
		require.True(t, strings.HasPrefix(got.Assignee, profile+"-"), got.Assignee)
		return got.Assignee
	}
	plain := oneOffFor("bare", "temp")
	assert.NotContains(t, toolNames(t, mcpSession(t, n, agentToken(t, n, plain))), "search__query", "bare carries temp and nothing beside it, so it is chosen, and reaches no ha tool")
	opus := oneOffFor("fake", "temp", "opus", "ha")
	assert.Contains(t, toolNames(t, mcpSession(t, n, agentToken(t, n, opus))), "search__query", "an explicit ha tag reaches the search tool")
	night := oneOffFor("fake", "temp", "night")
	assert.NotContains(t, toolNames(t, mcpSession(t, n, agentToken(t, n, night))), "search__query")
}

func TestANodeWithUnconvertedConferralDoesNotStart(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	require.NoError(t, os.MkdirAll(state, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(state, grantsFile), []byte(`{"version":1,"grants":[{"subject":"agent:boss","kind":"tool","tag":"ha"}]}`), 0o600))
	cfg := &config.Config{
		Orchestrator: config.Orchestrator{Node: "n1", StateDir: state, ProfilesDir: filepath.Join(state, "profiles"), TmuxSocket: "pao-unused", MessageWindow: 10, Level: 1,
			Tags: map[string]config.Bundle{"ha": {Tools: []string{"ha__TurnOn"}}}},
	}
	err := Run(context.Background(), cfg, token, Options{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "complete tag conversion")
}

func TestATasksTagsCarryAToolWhenOneOfThemIsItsBundle(t *testing.T) {
	tools := taskTools{tools: map[string][]string{"search__query": {"ha", "lights"}}}
	assert.True(t, tools.Carried([]string{"temp", "lights"}, "search__query"))
	assert.False(t, tools.Carried([]string{"temp"}, "search__query"))
	assert.False(t, tools.Carried([]string{"ha"}, "other__tool"))
}
