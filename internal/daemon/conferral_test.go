package daemon

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mcpsrv"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
)

// TestWhatAnAgentCarriesDependsOnWhatKindOfAgentItIs pins ADR-0065 point 8,
// as ADR-0068 point 6 amends it, at the call: a one-off carries its recipe's
// tags and its task's, which it was started with, and only while it works the
// task.
func TestWhatAnAgentCarriesDependsOnWhatKindOfAgentItIs(t *testing.T) {
	reg := registry.New()
	require.NoError(t, reg.Add(core.Profile{Name: "boss", Tags: []string{"ha", "alice"}}))
	require.NoError(t, reg.Add(core.Profile{Name: "far", Tags: []string{"ha"}, Node: "n2"}))
	require.NoError(t, reg.AddTemp(core.Profile{Name: "tmp-a", Tags: []string{"temp", "ha"}}, registry.TempInfo{Created: time.Now(), Recipe: "fake"}))
	require.NoError(t, reg.AddTemp(core.Profile{Name: "one", Tags: []string{"temp", "ha", "reports"}}, registry.TempInfo{Created: time.Now(), Recipe: "fake", OneOff: true}))
	require.NoError(t, reg.AddTemp(core.Profile{Name: "fresh", Tags: []string{"temp", "ha"}}, registry.TempInfo{Created: time.Now(), Recipe: "fake", OneOff: true}))
	runs := map[string]task.Task{"one": {Tags: []string{"reports"}}}
	carries := carriedTags(reg, func(a string) (task.Task, bool) { t, ok := runs[a]; return t, ok })

	assert.Equal(t, []string{"ha", "alice"}, carries("boss"), "a configured agent: its file's tags")
	assert.Equal(t, []string{"temp", "ha"}, carries("tmp-a"), "a spawned agent: its recipe's and its spawn's")
	assert.Equal(t, []string{"temp", "ha", "reports"}, carries("one"), "a one-off at work: its recipe's and its task's, as it was started")
	assert.Empty(t, carries("fresh"), "a one-off before its task: nothing")
	assert.Empty(t, carries("far"), "an agent on another node: nothing here")
	assert.Empty(t, carries("ghost"))

	m := access.Matrix{Grants: grantsOf{"operator": {{Subject: access.Operator, Kind: access.ResourceTool, Tag: "ha"}}}, Carries: carries}
	haTool := access.ToolResource("ha__TurnOn", []string{"ha"})
	assert.True(t, m.Allow(access.Agent("boss"), access.CallTool, haTool))
	assert.True(t, m.Allow(access.Agent("one"), access.CallTool, haTool), "the recipe's ha, which its owner held to start it")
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

func TestANodeStartsOnlyOnceCarryingConfersNothingUnseen(t *testing.T) {
	state := t.TempDir()
	cfg := &config.Config{
		Orchestrator: config.Orchestrator{StateDir: state, RecipesDir: filepath.Join(state, "recipes"),
			Tags: map[string]config.Bundle{"ha": {Tools: []string{"ha__TurnOn"}}}},
		Profiles: []core.Profile{{Name: "boss", Tags: []string{"ha", "alice"}}},
	}
	err := conferralGate(cfg)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "boss:ha")
	assert.Contains(t, err.Error(), "pao config migrate")
	_, statErr := os.Stat(filepath.Join(state, config.ConferralMarker))
	assert.True(t, os.IsNotExist(statErr), "nothing is taken as done")

	cfg.Profiles[0].Tags = []string{"alice", "main"}
	require.NoError(t, conferralGate(cfg), "tags that carry nothing confer nothing")
	_, statErr = os.Stat(filepath.Join(state, config.ConferralMarker))
	require.NoError(t, statErr, "the node is marked converted")

	cfg.Profiles[0].Tags = []string{"ha"}
	assert.NoError(t, conferralGate(cfg), "once converted, carrying a tag is the operator's choice")
}

func TestANodeWithAnAgentsToolGrantDoesNotStartUnconverted(t *testing.T) {
	state := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(state, grantsFile), []byte(`{"version":1,"grants":[{"subject":"agent:boss","kind":"tool","tag":"ha"}]}`), 0o600))
	cfg := &config.Config{
		Orchestrator: config.Orchestrator{StateDir: state, RecipesDir: filepath.Join(state, "recipes")},
		Profiles:     []core.Profile{{Name: "boss"}},
	}
	err := conferralGate(cfg)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "agent:boss holds tool-tag grants ha, which become tags on it")
}

func TestTheGovernorStillReachesItsProposeToolByGrant(t *testing.T) {
	assert.Contains(t, config.GrantedTools, mcpsrv.ToolPropose, "the list names pao's own tool")
	m := access.Matrix{
		Grants:  grantsOf{"agent:gov": {{Subject: access.Agent("gov"), Kind: access.ResourceTool, Name: mcpsrv.ToolPropose}}},
		Granted: func(tool string) bool { return slices.Contains(config.GrantedTools, tool) },
		Carries: func(string) []string { return nil },
	}
	assert.True(t, m.Allow(access.Agent("gov"), access.CallTool, access.ToolResource(mcpsrv.ToolPropose, nil)))
	assert.False(t, m.Allow(access.Agent("bee"), access.CallTool, access.ToolResource(mcpsrv.ToolPropose, nil)), "only by its grant")
}

// TestAOneOffReachesOnlyWhatItsTasksTagsCarry runs ADR-0065 point 8 on a real
// node: one-offs from a recipe that carries ha are given the tools of ha only
// when their task carries ha, never because their recipe does.
// TestAOneOffReachesWhatItsRecipesAndTasksTagsCarry pins ADR-0068 point 6, as
// ADR-0107 amends it, through the node: a one-off carries its recipe's tags,
// which include its task's, the recipe carrying the least beside the task is
// the one chosen, so a task that does not ask for ha runs without it, and a
// task no recipe carries every tag of waits.
func TestAOneOffReachesWhatItsRecipesAndTasksTagsCarry(t *testing.T) {
	url, _ := searchUpstream(t, "upstream-secret")
	t.Setenv(upstreamCredEnv, "upstream-secret")
	no := false
	n := startNodeWith(t, map[string]string{"a": ""}, func(dir, script string, cfg *config.Config) {
		rdir := filepath.Join(dir, "recipes")
		require.NoError(t, os.MkdirAll(rdir, 0o700))
		for name, tags := range map[string]string{"bare": "[temp]", "fake": "[temp, ha, opus]"} {
			body := strings.Replace(goodRecipe(name), "  backend: claude-code\n", "  backend: claude-code\n  account: local\n", 1)
			body = strings.Replace(body, "tags: [temp]\n", "tags: "+tags+"\n", 1)
			require.NoError(t, os.WriteFile(filepath.Join(rdir, name+".yaml"), []byte(strings.ReplaceAll(body, "@@SCRIPT@@", script)), 0o600))
		}
		cfg.Orchestrator.RecipesDir = rdir
		cfg.Orchestrator.Accounts = []config.Account{{Name: "local", Metered: &no}}
		cfg.Orchestrator.MCPUpstreams = []config.MCPUpstream{{
			Name: "search", URL: url, CredentialEnv: upstreamCredEnv,
			Tools: map[string]config.UpstreamTool{"query": {Tags: []string{"ha"}, Risk: gate.RiskRead}},
		}}
		cfg.Orchestrator.Tags = map[string]config.Bundle{"ha": {Tools: []string{"search__query"}}}
	}, func(o *Options) { o.DispatchEvery = 50 * time.Millisecond })
	ctx := context.Background()
	_, err := n.client.AddGrant(ctx, local.GrantJSON{Subject: "operator", Kind: "agent", Tag: "ha"})
	require.NoError(t, err)

	oneOffFor := func(recipe string, tags ...string) string {
		created, err := n.client.CreateTask(ctx, local.NewTaskJSON{Title: "Look", Description: "Look it up.", Done: "Looked.", Tags: tags})
		require.NoError(t, err)
		var got local.TaskJSON
		require.Eventually(t, func() bool {
			got, err = n.client.Task(ctx, created.ID)
			return err == nil && got.Assignee != ""
		}, 15*time.Second, 50*time.Millisecond)
		require.True(t, strings.HasPrefix(got.Assignee, recipe+"-"), got.Assignee)
		return got.Assignee
	}
	plain := oneOffFor("bare", "temp")
	assert.NotContains(t, toolNames(t, mcpSession(t, n, agentToken(t, n, plain))), "search__query", "bare carries temp and nothing beside it, so it is chosen, and reaches no ha tool")
	opus := oneOffFor("fake", "temp", "opus")
	assert.Contains(t, toolNames(t, mcpSession(t, n, agentToken(t, n, opus))), "search__query", "opus picks fake, whose own ha the one-off carries, though its task does not ask for ha")
	created, err := n.client.CreateTask(ctx, local.NewTaskJSON{Title: "Night", Description: "Look at night.", Done: "Looked.", Tags: []string{"temp", "night"}})
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		got, err := n.client.Task(ctx, created.ID)
		return err == nil && len(got.Log) > 0 && strings.Contains(got.Log[len(got.Log)-1].Text, "no recipe carries every one of its tags")
	}, 15*time.Second, 50*time.Millisecond, "no recipe carries night, so the task waits rather than run on bare (ADR-0107)")
	got, err := n.client.Task(ctx, created.ID)
	require.NoError(t, err)
	assert.Empty(t, got.Assignee)
}

func TestANodeWithUnconvertedConferralDoesNotStart(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	cfg := &config.Config{
		Orchestrator: config.Orchestrator{Node: "n1", StateDir: state, RecipesDir: filepath.Join(state, "recipes"), TmuxSocket: "pao-unused", MessageWindow: 10, Level: 1,
			Tags: map[string]config.Bundle{"ha": {Tools: []string{"ha__TurnOn"}}}},
		Profiles: []core.Profile{{Name: "boss", Tags: []string{"ha"}, Transcript: core.Transcript{Format: "claude-code"}}},
	}
	err := Run(context.Background(), cfg, token, Options{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "pao config migrate")
}

func TestATasksTagsCarryAToolWhenOneOfThemIsItsBundle(t *testing.T) {
	tools := taskTools{tools: map[string][]string{"search__query": {"ha", "lights"}}}
	assert.True(t, tools.Carried([]string{"temp", "lights"}, "search__query"))
	assert.False(t, tools.Carried([]string{"temp"}, "search__query"))
	assert.False(t, tools.Carried([]string{"ha"}, "other__tool"))
}
