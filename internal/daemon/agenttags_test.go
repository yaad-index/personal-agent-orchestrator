package daemon

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mcpsrv"
)

func listedTags(t *testing.T, n *node, agent string) []string {
	t.Helper()
	for _, a := range mcpCall[struct{ Agents []mcpsrv.AgentInfo }](t, mcpSession(t, n, token), "list_agents", nil).Agents {
		if a.Name == agent {
			return a.Tags
		}
	}
	return nil
}

// TestARunningConfiguredAgentsTagsChangeWithoutARestartAndOutlastOne pins
// ADR-0068 point 7 for a configured agent: the change is written to its file,
// held to a save's checks, and is what it carries while it keeps running.
func TestARunningConfiguredAgentsTagsChangeWithoutARestartAndOutlastOne(t *testing.T) {
	var agents string
	no := false
	n := startNodeWith(t, map[string]string{"a": ""}, func(dir, script string, cfg *config.Config) {
		cfg.Orchestrator.Accounts = []config.Account{{Name: "local", Metered: &no}}
		cfg.Orchestrator.ProfilesDir = filepath.Join(dir, "profiles")
		cfg.Orchestrator.AgentsDir = filepath.Join(dir, "agents")
		agents = cfg.Orchestrator.AgentsDir
		require.NoError(t, os.MkdirAll(cfg.Orchestrator.ProfilesDir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(cfg.Orchestrator.ProfilesDir, "echo.yaml"), []byte("backend: claude-code\naccount: local\n"+
			"startup:\n  command: \"env TRANSCRIPT="+filepath.Join(dir, "transcripts", "b.jsonl")+" sh "+script+"\"\n"+
			"  ready_pattern: READY>\n  ready_timeout: 700ms\ntranscript:\n  format: claude-code\n"), 0o600))
	}, func(o *Options) { o.DispatchEvery = 50 * time.Millisecond })
	ctx := context.Background()
	text := "# b keeps the notes\nname: b\nprofile: echo\nuser: alice\ntags: [team, old, alice]\nworkdir: " + n.dir + "\n" +
		"transcript:\n  path: " + filepath.Join(n.dir, "transcripts", "b.jsonl") + "\n"
	_, err := n.client.CreateProfile(ctx, text)
	require.NoError(t, err)
	_, err = n.client.Post(ctx, "human", "hi", "name", "b")
	require.NoError(t, err)
	assert.Equal(t, "echo: [human]: hi", n.next(t).Text, "b is running")

	out, err := n.client.ChangeAgentTags(ctx, "b", local.TagChangeJSON{Add: []string{"night"}, Remove: []string{"old"}})
	tags := out.Tags
	require.NoError(t, err)
	assert.Equal(t, []string{"team", "alice", "night"}, tags)
	assert.Equal(t, []string{"team", "alice", "night"}, listedTags(t, n, "b"), "carried at once, with no restart")
	b, err := os.ReadFile(filepath.Join(agents, "b.yaml"))
	require.NoError(t, err)
	assert.Contains(t, string(b), "night", "written to its file, so a restart keeps it")
	assert.NotContains(t, string(b), "old")
	assert.Contains(t, string(b), "# b keeps the notes", "and the rest of the file kept")
	_, err = n.client.Post(ctx, "human", "still", "name", "b")
	require.NoError(t, err)
	assert.Equal(t, "echo: [human]: still", n.next(t).Text, "the same session goes on")

	require.NoError(t, n.client.AddSubject(ctx, "dave"))
	_, err = n.client.ChangeAgentTags(ctx, "b", local.TagChangeJSON{Add: []string{"dave"}})
	assert.ErrorContains(t, err, "400", "held to a save's checks: dave is a person's owner tag")
	_, err = n.client.ChangeAgentTags(ctx, "b", local.TagChangeJSON{Add: []string{"Bad Tag"}})
	assert.ErrorContains(t, err, "400")
	_, err = n.client.ChangeAgentTags(ctx, "b", local.TagChangeJSON{Add: []string{"team"}, Remove: []string{"team"}})
	assert.ErrorContains(t, err, "400", "a tag both added and removed")
	_, err = n.client.ChangeAgentTags(ctx, "ghost", local.TagChangeJSON{Add: []string{"x"}})
	assert.ErrorContains(t, err, "404")
	assert.Equal(t, []string{"team", "alice", "night"}, listedTags(t, n, "b"), "a refused change changes nothing")

	// A run that needs a tag its agent loses is paused, and taken back.
	created, err := n.client.CreateTask(ctx, local.NewTaskJSON{Profile: "echo", Title: "Night", Description: "At night.", Done: "Done.", Tags: []string{"night"}})
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		got, err := n.client.Task(ctx, created.ID)
		return err == nil && got.Assignee == "b"
	}, 10*time.Second, 50*time.Millisecond)
	_, err = n.client.ChangeAgentTags(ctx, "b", local.TagChangeJSON{Remove: []string{"night"}})
	require.NoError(t, err)
	got, err := n.client.Task(ctx, created.ID)
	require.NoError(t, err)
	assert.Equal(t, "paused", string(got.Status))
	assert.Empty(t, got.Assignee)

	// A person's tags are changed on the same surface, and kept on its record.
	subjTags, err := n.client.ChangeSubjectTags(ctx, "dave", local.TagChangeJSON{Add: []string{"opus"}})
	require.NoError(t, err)
	assert.Equal(t, []string{"opus"}, subjTags)
	subs, err := n.client.Subjects(ctx)
	require.NoError(t, err)
	for _, s := range subs {
		if s.Name == "dave" {
			assert.Equal(t, []string{"opus"}, s.Tags)
		}
	}
}

// TestATemporaryAgentReachesWhatItsNewTagCarriesFromItsNextCall pins ADR-0068
// point 7 for a temporary agent: what it reaches follows its tags at once.
func TestATemporaryAgentReachesWhatItsNewTagCarriesFromItsNextCall(t *testing.T) {
	url, _ := searchUpstream(t, "upstream-secret")
	t.Setenv(upstreamCredEnv, "upstream-secret")
	n := startNodeWith(t, map[string]string{"a": ""}, func(dir, script string, cfg *config.Config) {
		rdir := filepath.Join(dir, "profiles")
		require.NoError(t, os.MkdirAll(rdir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(rdir, "fake.yaml"), []byte(strings.ReplaceAll(goodProfileYAML("fake"), "@@SCRIPT@@", script)), 0o600))
		cfg.Orchestrator.ProfilesDir = rdir
		cfg.Orchestrator.MCPUpstreams = []config.MCPUpstream{{
			Name: "search", URL: url, CredentialEnv: upstreamCredEnv,
			Tools: map[string]config.UpstreamTool{"query": {Tags: []string{"ha"}, Risk: gate.RiskRead}},
		}}
		cfg.Orchestrator.Tags = map[string]config.Bundle{"ha": {Tools: []string{"search__query"}}}
	})
	ctx := context.Background()
	_, err := n.client.Spawn(ctx, "fake", "tmp-a", "")
	require.NoError(t, err)
	// The agent's session stays open, as a coding agent's does, and is told
	// when its tools change.
	changed := make(chan struct{}, 8)
	open, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, &mcp.ClientOptions{
		ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) { changed <- struct{}{} },
	}).Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: n.url + "/mcp", HTTPClient: &http.Client{Transport: bearerRT{agentToken(t, n, "tmp-a")}}, MaxRetries: -1,
	}, &mcp.ClientSessionOptions{ProtocolVersion: "2025-06-18"})
	require.NoError(t, err)
	t.Cleanup(func() { _ = open.Close() })
	assert.NotContains(t, toolNames(t, open), "search__query")

	out, err := n.client.ChangeAgentTags(ctx, "tmp-a", local.TagChangeJSON{Add: []string{"ha"}})
	tags := out.Tags
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"fake", "ha"}, tags)
	select {
	case <-changed:
	case <-time.After(10 * time.Second):
		t.Fatal("the agent's open session was not told its tools changed")
	}
	assert.Contains(t, toolNames(t, open), "search__query", "it now carries ha")

	_, err = n.client.ChangeAgentTags(ctx, "tmp-a", local.TagChangeJSON{Remove: []string{"ha"}})
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		return !strings.Contains(strings.Join(toolNames(t, mcpSession(t, n, agentToken(t, n, "tmp-a"))), ","), "search__query")
	}, 5*time.Second, 50*time.Millisecond, "and no longer once it is taken away")
}
