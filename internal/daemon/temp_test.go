package daemon

import (
	"context"
	"fmt"
	"net/http"
	"os"
	osexec "os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mcpsrv"
)

// tempProfileYAML is a profile whose agent is the fake backend, writing its
// transcript into the workdir it is spawned in.
func tempProfileYAML(script, name, ready, format string) string {
	return fmt.Sprintf(`# %s
description: a fake agent
backend: claude-code
startup:
  command: "env TRANSCRIPT={workdir}/t.jsonl sh %s"
  ready_pattern: %q
  ready_timeout: 700ms
transcript:
  path: "{workdir}/t.jsonl"
  format: %s
workdir:
  files:
    README.md: hello
tools: [Read]
`, name, script, ready, format)
}

func startTempNode(t *testing.T, profiles map[string]string, thresholds config.Temp, optFns ...func(*Options)) *node {
	t.Helper()
	return startNodeWith(t, map[string]string{"boss": ""}, func(dir, script string, cfg *testConfig) {
		rdir := filepath.Join(dir, "profiles")
		require.NoError(t, os.MkdirAll(rdir, 0o700))
		for name, body := range profiles {
			body = strings.ReplaceAll(body, "@@SCRIPT@@", script)
			require.NoError(t, os.WriteFile(filepath.Join(rdir, name+".yaml"), []byte(body), 0o600))
		}
		cfg.Orchestrator.ProfilesDir = rdir
		cfg.Orchestrator.Temp = thresholds
	}, optFns...)
}

// shippedProfileYAML is goodProfileYAML with the fake agent's script in the
// agent's workdir: a confined temp agent's /tmp is its own, so the fixture's
// folder under the host's /tmp is out of its sight (#1153).
func shippedProfileYAML(name string) string {
	var script strings.Builder
	for _, l := range strings.SplitAfter(fakeAgent, "\n") {
		if l != "" {
			script.WriteString("      " + l)
		}
	}
	return strings.Replace(tempProfileYAML("{workdir}/agent.sh", name, "READY>", "claude-code"),
		"    README.md: hello\n", "    README.md: hello\n    agent.sh: |\n"+script.String(), 1)
}

func goodProfileYAML(name string) string {
	return tempProfileYAML("@@SCRIPT@@", name, "READY>", "claude-code")
}

func tmuxHasSession(t *testing.T, n *node, name string) bool {
	t.Helper()
	// pao names its sessions "pao-<agent>".
	return osexec.Command("tmux", "-L", n.sock, "has-session", "-t", "=pao-"+name).Run() == nil
}

func agentByName(t *testing.T, n *node, name string) (apitypes.AgentJSON, bool) {
	t.Helper()
	agents, err := n.client.Agents(context.Background())
	require.NoError(t, err)
	for _, a := range agents {
		if a.Name == name {
			return a, true
		}
	}
	return apitypes.AgentJSON{}, false
}

func TestATemporaryAgentIsSpawnedUsedAndKilledWithItsOutputHarvested(t *testing.T) {
	n := startTempNode(t, map[string]string{"fake": goodProfileYAML("fake")}, config.Temp{})
	ctx := context.Background()

	name, err := n.client.Spawn(ctx, "fake", "tmp-a", "", "temp")
	require.NoError(t, err)
	assert.Equal(t, "tmp-a", name)

	info, found := nodeAgent(t, n, "tmp-a")
	require.True(t, found)
	assert.Equal(t, "fake", info.Profile)
	assert.Equal(t, filepath.Join(n.stateDir, "temp", "tmp-a"), info.Workdir, "every agent's workdir is shown")
	a, ok := agentByName(t, n, "tmp-a")
	require.True(t, ok)
	assert.Equal(t, "fake", a.Profile)
	assert.Equal(t, "local", a.Channel)
	assert.Equal(t, "running", a.State, "it was launched through the control plane at spawn")
	assert.Equal(t, "active", a.Flag)
	workdir := filepath.Join(n.stateDir, "temp", "tmp-a")
	assert.FileExists(t, filepath.Join(workdir, "README.md"))

	// It is an ordinary routable agent: a message to it by name, and by its profile's tag.
	rep, err := n.client.Post(ctx, "human", "hello temp", "name", "tmp-a")
	require.NoError(t, err)
	assert.Empty(t, rep.Results[0].Error)
	got := n.next(t)
	assert.Equal(t, "tmp-a", got.Sender)
	assert.Equal(t, "echo: [human]: hello temp", got.Text)
	rep, err = n.client.Post(ctx, "human", "by tag", "tag", "temp")
	require.NoError(t, err)
	require.Len(t, rep.Results, 1)
	assert.Equal(t, "tmp-a", rep.Results[0].Agent)
	assert.Equal(t, "echo: [human]: by tag", n.next(t).Text)

	// It produces an output file, then is killed.
	require.NoError(t, os.WriteFile(filepath.Join(workdir, "result.txt"), []byte("the answer"), 0o600))
	res, err := n.client.Kill(ctx, "tmp-a", false)
	require.NoError(t, err)
	assert.True(t, res.Harvest.Complete)
	assert.False(t, res.WorkdirKept)
	assert.Equal(t, "operator", res.Harvest.Requester)

	_, ok = agentByName(t, n, "tmp-a")
	assert.False(t, ok, "unregistered")
	assert.NoDirExists(t, workdir, "destroyed, after the harvest")
	assert.False(t, tmuxHasSession(t, n, "tmp-a"), "its session is gone")

	// The operator is told, privately.
	report := n.next(t)
	assert.Equal(t, "pao", report.Sender)
	assert.Contains(t, report.Text, res.Harvest.ID)
	assert.Contains(t, report.Text, "result.txt")

	// And the output is readable afterwards.
	b, err := n.client.HarvestFile(ctx, res.Harvest.ID, "result.txt")
	require.NoError(t, err)
	assert.Equal(t, "the answer", string(b))
	b, err = n.client.HarvestFile(ctx, res.Harvest.ID, "README.md")
	require.NoError(t, err)
	assert.Equal(t, "hello", string(b))
	m, err := n.client.Harvest(ctx, res.Harvest.ID)
	require.NoError(t, err)
	assert.Equal(t, "tmp-a", m.Agent)
	assert.Equal(t, []string{"temp", "fake"}, m.Tags)
	hs, err := n.client.Harvests(ctx)
	require.NoError(t, err)
	require.Len(t, hs, 1)
	require.NoError(t, n.client.DeleteHarvest(ctx, res.Harvest.ID))
	_, err = n.client.Harvest(ctx, res.Harvest.ID)
	require.ErrorContains(t, err, "404")
}

func TestAKilledNameIsSpawnedAgainAndFollowedAfresh(t *testing.T) {
	n := startTempNode(t, map[string]string{"fake": goodProfileYAML("fake")}, config.Temp{})
	ctx := context.Background()

	_, err := n.client.Spawn(ctx, "fake", "tmp-a", "", "temp")
	require.NoError(t, err)
	_, err = n.client.Post(ctx, "human", "one", "name", "tmp-a")
	require.NoError(t, err)
	assert.Equal(t, "echo: [human]: one", n.next(t).Text)
	_, err = n.client.Kill(ctx, "tmp-a", false)
	require.NoError(t, err)
	_ = n.next(t) // the harvest report

	_, err = n.client.Spawn(ctx, "fake", "tmp-a", "", "temp")
	require.NoError(t, err)
	_, err = n.client.Post(ctx, "human", "two", "name", "tmp-a")
	require.NoError(t, err)
	got := n.next(t)
	assert.Equal(t, "echo: [human]: two", got.Text, "the second life's output arrives: its transcript is followed again")
}

func TestOutputCountsAsActivityForTheIdleFlag(t *testing.T) {
	n := startTempNode(t, map[string]string{"fake": goodProfileYAML("fake")}, config.Temp{UnusedAfter: time.Hour, IdleAfter: time.Second})
	ctx := context.Background()
	_, err := n.client.Spawn(ctx, "fake", "tmp-a", "", "temp")
	require.NoError(t, err)
	_, err = n.client.Post(ctx, "human", "hi", "name", "tmp-a")
	require.NoError(t, err)
	_ = n.next(t)

	// 600ms on, the agent speaks without being spoken to.
	time.Sleep(600 * time.Millisecond)
	f, err := os.OpenFile(filepath.Join(n.stateDir, "temp", "tmp-a", "t.jsonl"), os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = f.WriteString(`{"type":"assistant","uuid":"x","message":{"role":"assistant","content":[{"type":"text","text":"unprompted"}]}}` + "\n")
	require.NoError(t, err)
	require.NoError(t, f.Close())
	assert.Equal(t, "unprompted", n.next(t).Text)

	// 1.2s after the message but 0.6s after the agent's own output: still active.
	time.Sleep(600 * time.Millisecond)
	a, _ := agentByName(t, n, "tmp-a")
	assert.Equal(t, "active", a.Flag, "the agent's output is activity, not only the messages sent to it")

	require.Eventually(t, func() bool {
		a, _ := agentByName(t, n, "tmp-a")
		return a.Flag == "idle"
	}, 5*time.Second, 100*time.Millisecond, "and with no activity at all it is flagged idle, and only flagged")
	_, ok := agentByName(t, n, "tmp-a")
	assert.True(t, ok, "idle never removes an agent")
}

func TestANeverUsedAgentIsFlaggedUnusedAndKeptAlive(t *testing.T) {
	n := startTempNode(t, map[string]string{"fake": goodProfileYAML("fake")}, config.Temp{UnusedAfter: 300 * time.Millisecond, IdleAfter: time.Hour})
	_, err := n.client.Spawn(context.Background(), "fake", "tmp-a", "")
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		a, _ := agentByName(t, n, "tmp-a")
		return a.Flag == "unused"
	}, 5*time.Second, 50*time.Millisecond)
	assert.True(t, tmuxHasSession(t, n, "tmp-a"), "flagged, not killed")
}

func TestSpawnAndKillErrorsHaveTheRightStatus(t *testing.T) {
	n := startTempNode(t, map[string]string{
		"fake":      goodProfileYAML("fake"),
		"badformat": tempProfileYAML("@@SCRIPT@@", "badformat", "READY>", "no-such-format"),
	}, config.Temp{})
	ctx := context.Background()
	status := func(err error, want string) {
		t.Helper()
		require.Error(t, err)
		assert.True(t, strings.HasPrefix(err.Error(), want), "got %q, want a %s", err, want)
	}

	_, err := n.client.Spawn(ctx, "nope", "", "")
	status(err, "404")
	_, err = n.client.Spawn(ctx, "fake", "Bad Name", "")
	status(err, "400")
	_, err = n.client.Spawn(ctx, "fake", "tmp-a", "no-such-channel")
	status(err, "400")
	_, err = n.client.Spawn(ctx, "badformat", "tmp-b", "")
	status(err, "404")
	assert.ErrorContains(t, err, "unknown transcript format")
	assert.NoDirExists(t, filepath.Join(n.stateDir, "temp", "tmp-b"), "nothing was left behind")
	_, err = n.client.Spawn(ctx, "fake", "boss", "")
	status(err, "409")

	_, err = n.client.Spawn(ctx, "fake", "tmp-a", "", "temp")
	require.NoError(t, err)
	_, err = n.client.Spawn(ctx, "fake", "tmp-a", "", "temp")
	status(err, "409")

	_, err = n.client.Kill(ctx, "missing", false)
	status(err, "404")
	_, err = n.client.HarvestFile(ctx, "no-such-id", "x")
	status(err, "404")
}

func TestAnAgentThatNeverBecomesReadyIsReportedAndKillable(t *testing.T) {
	n := startTempNode(t, map[string]string{"stuck": tempProfileYAML("@@SCRIPT@@", "stuck", "NEVER-MATCHES", "claude-code")}, config.Temp{})
	ctx := context.Background()

	name, err := n.client.Spawn(ctx, "stuck", "tmp-s", "")
	require.Error(t, err)
	assert.True(t, strings.HasPrefix(err.Error(), "502"), err.Error())
	assert.Equal(t, "tmp-s", name, "the name comes back so it can be inspected or killed")
	pane := n.next(t)
	assert.Contains(t, pane.Text, "not ready", "the operator is shown its pane, as for any agent")

	_, ok := agentByName(t, n, "tmp-s")
	assert.True(t, ok, "it stays until killed")
	res, err := n.client.Kill(ctx, "tmp-s", false)
	require.NoError(t, err, "an explicit kill removes it")
	assert.True(t, res.Harvest.Complete)
	_, ok = agentByName(t, n, "tmp-s")
	assert.False(t, ok)
}

func TestTheTempRoutesNeedTheToken(t *testing.T) {
	n := startTempNode(t, map[string]string{"fake": goodProfileYAML("fake")}, config.Temp{})
	for _, c := range []struct{ method, path string }{
		{"GET", "/v1/temp"}, {"POST", "/v1/temp"}, {"DELETE", "/v1/temp/x"},
		{"GET", "/v1/harvests"}, {"GET", "/v1/harvests/x"}, {"GET", "/v1/harvests/x/file?path=a"}, {"DELETE", "/v1/harvests/x"},
	} {
		for _, auth := range []string{"", "Bearer wrong", "test-token"} {
			req, err := http.NewRequest(c.method, n.url+c.path, strings.NewReader("{}"))
			require.NoError(t, err)
			if auth != "" {
				req.Header.Set("Authorization", auth)
			}
			resp, err := http.DefaultClient.Do(req)
			require.NoError(t, err)
			_ = resp.Body.Close()
			assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, "%s %s with %q", c.method, c.path, auth)
		}
	}
}

func TestATempAgentSpeaksOnTheChannelItWasBoundTo(t *testing.T) {
	n := startTempNode(t, map[string]string{"fake": goodProfileYAML("fake")}, config.Temp{})
	ctx := context.Background()
	_, err := n.client.Spawn(ctx, "fake", "tmp-a", "local")
	require.NoError(t, err)
	_, err = n.client.Post(ctx, "human", "x", "name", "tmp-a")
	require.NoError(t, err)
	got := n.next(t)
	assert.Equal(t, "tmp-a", got.Sender, "on the channel it was bound to")
}

func TestAnOperatorSpawnCarriesTheExtraTagsItAsksFor(t *testing.T) {
	n := startTempNode(t, map[string]string{"fake": goodProfileYAML("fake")}, config.Temp{})
	ctx := context.Background()

	_, err := n.client.Spawn(ctx, "fake", "tmp-t", "", "team")
	require.NoError(t, err)
	var tags []string
	for _, a := range mcpCall[struct{ Agents []mcpsrv.AgentInfo }](t, mcpSession(t, n, token), "list_agents", nil).Agents {
		if a.Name == "tmp-t" {
			tags = a.Tags
		}
	}
	assert.Equal(t, []string{"team", "fake"}, tags)

	// Over MCP, the same.
	op := mcpSession(t, n, token)
	_ = mcpCall[struct{ Name string }](t, op, "spawn_agent", map[string]any{"profile": "fake", "name": "tmp-m", "tags": []string{"temp", "team"}})
	var mtags []string
	for _, a := range mcpCall[struct{ Agents []mcpsrv.AgentInfo }](t, op, "list_agents", nil).Agents {
		if a.Name == "tmp-m" {
			mtags = a.Tags
		}
	}
	assert.Equal(t, []string{"temp", "team", "fake"}, mtags)

	// The tag is real reach: without its profile's tag, the operator still
	// reaches the agent by the one it added.
	_, err = n.client.RemoveGrant(ctx, opTemp)
	require.NoError(t, err)
	_, err = n.client.Kill(ctx, "tmp-t", false)
	require.NoError(t, err)
}

func TestASpawnWhoseLaunchProfileNamesAnAccountTheNodeLacksIsRefused(t *testing.T) {
	withAccount := func(name, account string) string {
		return strings.Replace(goodProfileYAML(name), "backend: claude-code\n", "backend: claude-code\naccount: "+account+"\n", 1)
	}
	no := false
	n := startNodeWith(t, map[string]string{"boss": ""}, func(dir, script string, cfg *testConfig) {
		rdir := filepath.Join(dir, "profiles")
		require.NoError(t, os.MkdirAll(rdir, 0o700))
		for name, account := range map[string]string{"known": "local", "unknown": "elsewhere"} {
			body := strings.ReplaceAll(withAccount(name, account), "@@SCRIPT@@", script)
			require.NoError(t, os.WriteFile(filepath.Join(rdir, name+".yaml"), []byte(body), 0o600))
		}
		cfg.Orchestrator.ProfilesDir = rdir
		cfg.Orchestrator.Accounts = []config.Account{{Name: "local", Metered: &no}}
	})
	ctx := context.Background()

	_, err := n.client.Spawn(ctx, "unknown", "tmp-u", "")
	require.Error(t, err)
	assert.True(t, strings.HasPrefix(err.Error(), "404"), "got %q", err)
	assert.Contains(t, err.Error(), `account "elsewhere" is not a configured account`)
	assert.NoDirExists(t, filepath.Join(n.stateDir, "temp", "tmp-u"), "nothing was left behind")
	_, ok := agentByName(t, n, "tmp-u")
	assert.False(t, ok)

	// The same profile naming an account the node has spawns.
	_, err = n.client.Spawn(ctx, "known", "tmp-k", "")
	require.NoError(t, err)
	_, ok = agentByName(t, n, "tmp-k")
	assert.True(t, ok)
}

func TestALaunchProfileItsBackendCannotRunFailsTheLoad(t *testing.T) {
	dir := t.TempDir()
	profile := "backend: other\ninherit: [instructions, mcp, skills, settings, memory]\n" +
		"startup:\n  command: run\n  ready_pattern: R\n  ready_timeout: 5s\ntranscript:\n  format: claude-code\nworkdir:\n  files:\n    README.md: hi\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "r.yaml"), []byte(profile), 0o600))
	o := config.Orchestrator{ProfilesDir: dir}
	set, err := compiledBackends().loadLaunchProfiles(o)
	require.NoError(t, err, "a profile its backend can run loads")
	assert.Equal(t, []string{"r"}, set.Names())

	o.ProfileDefaults.Tools.Disable = &[]string{"AskUserQuestion"}
	err = loadErr(t, o)
	require.Error(t, err, "the node's default tools apply to a profile before any agent spawns from it")
	assert.Contains(t, err.Error(), "r.yaml")
	assert.Contains(t, err.Error(), "cannot turn its tools off")
}

func TestATemporaryAgentsBackendIsCheckedWithTheNodesDefaults(t *testing.T) {
	p := core.Profile{Name: "t", Backend: "other", Inherit: []string{"instructions", "mcp", "skills", "settings", "memory"},
		Transcript: core.Transcript{Format: "claude-code"}}
	o := config.Orchestrator{}
	require.NoError(t, compiledBackends().tempProfileCheck(fixed(o))(p))

	o.ProfileDefaults.Tools.Disable = &[]string{"AskUserQuestion"}
	err := compiledBackends().tempProfileCheck(fixed(o))(p)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "with profile_defaults")
}

// nodeAgent is the node's own view of an agent, as /v1/node gives it.
func nodeAgent(t *testing.T, n *node, name string) (apitypes.NodeAgentJSON, bool) {
	t.Helper()
	info, err := n.client.Node(context.Background())
	require.NoError(t, err)
	for _, a := range info.Agents {
		if a.Name == name {
			return a, true
		}
	}
	return apitypes.NodeAgentJSON{}, false
}

// A launch seeded from the latest harvest of its profile continues it, through
// the operator's own surface: the harvest is listed for the profile, becomes
// the new agent's working directory, and the agent is told so (ADR-0089).
func TestASeededLaunchContinuesTheLatestHarvestOfItsProfile(t *testing.T) {
	writer := strings.Replace(goodProfileYAML("writer"), "backend: claude-code\n", "backend: claude-code\ninstructions: CLAUDE.md\n", 1)
	n := startTempNode(t, map[string]string{"writer": writer, "fake": goodProfileYAML("fake")}, config.Temp{})
	ctx := context.Background()

	_, err := n.client.Spawn(ctx, "writer", "tmp-a", "", "temp")
	require.NoError(t, err)
	_, err = n.client.Post(ctx, "human", "one", "name", "tmp-a")
	require.NoError(t, err)
	assert.Equal(t, "echo: [human]: one", n.next(t).Text)
	require.NoError(t, os.WriteFile(filepath.Join(n.stateDir, "temp", "tmp-a", "notes.md"), []byte("day one"), 0o600))
	res, err := n.client.Kill(ctx, "tmp-a", false)
	require.NoError(t, err)
	_ = n.next(t) // the harvest report

	hs, err := n.client.Lineage(ctx, "writer")
	require.NoError(t, err)
	require.Len(t, hs, 1)
	assert.Equal(t, res.Harvest.ID, hs[0].ID)
	assert.Equal(t, "writer", hs[0].Profile)
	none, err := n.client.Lineage(ctx, "fake")
	require.NoError(t, err)
	assert.Empty(t, none)

	_, err = n.client.SpawnAs(ctx, apitypes.SpawnRequestJSON{Profile: "writer", Name: "tmp-b", Tags: []string{"team"}, Seed: "latest"})
	require.NoError(t, err)
	wd := filepath.Join(n.stateDir, "temp", "tmp-b")
	b, err := os.ReadFile(filepath.Join(wd, "notes.md"))
	require.NoError(t, err)
	assert.Equal(t, "day one", string(b), "what the last run left")
	b, err = os.ReadFile(filepath.Join(wd, "CLAUDE.md"))
	require.NoError(t, err)
	assert.Contains(t, string(b), "Your working directory continues harvest "+res.Harvest.ID+" of agent tmp-a")

	_, err = n.client.Post(ctx, "human", "two", "name", "tmp-b")
	require.NoError(t, err)
	assert.Equal(t, "echo: [human]: two", n.next(t).Text, "its own output, not the last run's again")

	// What the seeded run leaves records what it was made on top of, and
	// the operator changes it file by file, each change marked on it.
	second, err := n.client.Kill(ctx, "tmp-b", false)
	require.NoError(t, err)
	_ = n.next(t) // the harvest report
	assert.Equal(t, res.Harvest.ID, second.Harvest.Seed)
	assert.Equal(t, "writer", second.Harvest.Profile)
	assert.Equal(t, "tmp-b", second.Harvest.Agent)
	assert.Equal(t, []string{"team", "writer"}, second.Harvest.Tags)
	got, err := n.client.Harvest(ctx, second.Harvest.ID)
	require.NoError(t, err)
	assert.Equal(t, res.Harvest.ID, got.Seed)
	assert.Empty(t, got.Changes)

	_, err = n.client.SpawnAs(ctx, apitypes.SpawnRequestJSON{Profile: "fake", Name: "tmp-c", Seed: "latest"})
	assert.ErrorContains(t, err, "400", "a profile with no harvest, and no instructions file, is refused")
	_, err = n.client.SpawnAs(ctx, apitypes.SpawnRequestJSON{Profile: "writer", Name: "tmp-c", Seed: "writer-20261209t120000z-abcdef"})
	assert.ErrorContains(t, err, "404")
}

// The operator's end without collecting, through the node's API, removes the
// agent and its workdir and keeps no harvest (ADR-0092).
func TestTheOperatorEndsATemporaryAgentWithoutCollecting(t *testing.T) {
	n := startTempNode(t, map[string]string{"fake": goodProfileYAML("fake")}, config.Temp{})
	ctx := context.Background()

	_, err := n.client.Spawn(ctx, "fake", "tmp-a", "", "temp")
	require.NoError(t, err)
	workdir := filepath.Join(n.stateDir, "temp", "tmp-a")
	require.NoError(t, os.WriteFile(filepath.Join(workdir, "looked-up.txt"), []byte("x"), 0o600))

	res, err := n.client.Kill(ctx, "tmp-a", true)
	require.NoError(t, err)
	assert.True(t, res.NotCollected)
	assert.Empty(t, res.Harvest.ID)
	assert.NoDirExists(t, workdir)
	_, ok := agentByName(t, n, "tmp-a")
	assert.False(t, ok)
	assert.False(t, tmuxHasSession(t, n, "tmp-a"))
	hs, err := n.client.Harvests(ctx)
	require.NoError(t, err)
	assert.Empty(t, hs, "nothing was harvested")
	assert.Equal(t, "ended without collecting: nothing it made was kept", n.next(t).Text)
}

// loadErr loads the node's profiles and returns why files were left out, nil
// when none was.
func loadErr(t *testing.T, o config.Orchestrator) error {
	t.Helper()
	set, err := compiledBackends().loadLaunchProfiles(o)
	require.NoError(t, err)
	return set.Err()
}

func TestALaunchProfileTheNodeCannotRunIsLeftOutAndTheOthersStillLoad(t *testing.T) {
	dir := t.TempDir()
	good := "# %s\nbackend: claude-code\n" +
		"startup:\n  command: run\n  ready_pattern: R\n  ready_timeout: 5s\ntranscript:\n  format: claude-code\nworkdir:\n  files:\n    README.md: hi\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ok.yaml"), []byte(fmt.Sprintf(good, "ok")), 0o600))
	bad := strings.Replace(fmt.Sprintf(good, "bad"), "backend: claude-code", "backend: nope", 1)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "bad.yaml"), []byte(bad), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "torn.yaml"), []byte("name: torn\nprofile: {}\n"), 0o600))
	o := config.Orchestrator{ProfilesDir: dir}

	set, err := compiledBackends().loadLaunchProfiles(o)
	require.NoError(t, err)
	assert.Equal(t, []string{"ok"}, set.Names(), "neither a file that does not parse nor one the node cannot run hides the others")
	var left []string
	for _, f := range set.Failed() {
		left = append(left, filepath.Base(f.Path))
	}
	assert.ElementsMatch(t, []string{"bad.yaml", "torn.yaml"}, left)

	_, err = CheckLaunchProfiles(o)
	require.Error(t, err, "config check still fails on a file left out")
	assert.Contains(t, err.Error(), "bad.yaml")
	assert.Contains(t, err.Error(), "torn.yaml")
}

func TestDocumentedReviewerProfile(t *testing.T) {
	b, err := os.ReadFile("../../docs/codex.md")
	require.NoError(t, err)
	_, example, ok := strings.Cut(string(b), "# profiles/codex-personal.yaml\n")
	require.True(t, ok)
	example, _, ok = strings.Cut(example, "```")
	require.True(t, ok)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "codex-personal.yaml"), []byte(""+example), 0600))
	o := config.Orchestrator{ProfilesDir: dir, Accounts: []config.Account{{Name: "personal", LoginOwner: "alice", WorkspaceID: "11111111-1111-4111-8111-111111111111"}}}
	_, err = CheckLaunchProfiles(o)
	require.NoError(t, err)
	set, err := compiledBackends().loadLaunchProfiles(o)
	require.NoError(t, err)
	r, ok := set.Get("codex-personal")
	require.True(t, ok)
	t.Setenv("HOME", t.TempDir())
	p, err := r.Instantiate("r1", t.TempDir(), compiledBackends().locate)
	require.NoError(t, err)
	p.User = "bob"
	require.Error(t, resolveProvisionedLogin(&p, o))
	p.User = "alice"
	require.NoError(t, resolveProvisionedLogin(&p, o))
	require.NoError(t, compiledBackends().tempProfileCheck(func() config.Orchestrator { return o })(p))
	o.Accounts[0].WorkspaceID = "22222222-2222-4222-8222-222222222222"
	require.Error(t, resolveProvisionedLogin(&p, o))
	o.Accounts[0].LoginOwner = ""
	_, err = CheckLaunchProfiles(o)
	require.Error(t, err)
}
