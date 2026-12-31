package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

// TestARestartedPaoTakesBackATemporaryAgentAsItWas runs ADR-0093 on a real
// node: a temporary agent outlives a restart and is taken back as a configured
// agent is. It is not started again, keeps its token, its profile, channel and
// tags, is reached as before, and a kill ends it as any kill does.
func TestARestartedPaoTakesBackATemporaryAgentAsItWas(t *testing.T) {
	n := startTempNode(t, map[string]string{"fake": goodProfileYAML("fake")}, config.Temp{})
	ctx := context.Background()
	_, err := n.client.Spawn(ctx, "fake", "test", "", "extra")
	require.NoError(t, err)
	_, err = n.client.Post(ctx, "human", "hi", "name", "test")
	require.NoError(t, err)
	assert.Equal(t, "echo: [human]: hi", n.next(t).Text)
	pid := panePID(t, n, "test")
	token := agentToken(t, n, "test")

	n.restart(t)

	a, ok := agentByName(t, n, "test")
	require.True(t, ok, "it is an agent of the node again")
	assert.Equal(t, "fake", a.Profile)
	assert.Equal(t, "local", a.Channel)
	assert.Equal(t, "running", a.State)
	assert.Equal(t, pid, panePID(t, n, "test"), "it was not started again")
	assert.Equal(t, token, agentToken(t, n, "test"), "it keeps the token it was started with")
	assert.Equal(t, http.StatusOK, mcpStatus(t, n.url, token), "and pao accepts its calls with it")
	left := tempLeft(t, n)
	assert.Empty(t, left, "nothing is left by the restart")

	rep, err := n.client.Post(ctx, "human", "again", "tag", "extra")
	require.NoError(t, err)
	require.Len(t, rep.Results, 1, "it carries the tag it was launched with")
	assert.Equal(t, "echo: [human]: again", n.next(t).Text, "its transcript is followed from where it stood")

	_, err = n.client.Spawn(ctx, "fake", "test", "")
	require.Error(t, err, "its name is its own")

	k, err := n.client.Kill(ctx, "test", false)
	require.NoError(t, err)
	assert.True(t, k.Harvest.Complete)
	assert.Equal(t, "fake", k.Harvest.Profile)
	assert.Contains(t, k.Harvest.Tags, "extra")
	assert.False(t, tmuxHasSession(t, n, "test"))
	assert.NotContains(t, readRecords(t, n), "test", "its record goes with it")

	n.restart(t)
	_, ok = agentByName(t, n, "test")
	assert.False(t, ok, "a killed agent is not taken back")
}

// TestATemporaryAgentTakenBackKeepsItsChangedTags: a tag taken from a running
// temporary agent stays taken across a restart.
func TestATemporaryAgentTakenBackKeepsItsChangedTags(t *testing.T) {
	n := startTempNode(t, map[string]string{"fake": goodProfileYAML("fake")}, config.Temp{})
	ctx := context.Background()
	_, err := n.client.Spawn(ctx, "fake", "test", "", "extra")
	require.NoError(t, err)
	_, err = n.client.ChangeAgentTags(ctx, "test", apitypes.TagChangeJSON{Remove: []string{"extra"}, Add: []string{"later"}})
	require.NoError(t, err)

	n.restart(t)

	rep, err := n.client.Post(ctx, "human", "x", "tag", "extra")
	if err == nil {
		assert.Empty(t, rep.Results, "the tag taken from it is not given back")
	}
	rep, err = n.client.Post(ctx, "human", "y", "tag", "later")
	require.NoError(t, err)
	require.Len(t, rep.Results, 1, "the tag given to it is kept")
	assert.Equal(t, "test", rep.Results[0].Agent)
}

// TestATemporaryAgentFromBeforeRecordsIsStillLeftByARestart: a session with
// no record, as one an older pao spawned has, is what ADR-0084 says: reported
// and left, then ended through pao.
func TestATemporaryAgentFromBeforeRecordsIsStillLeftByARestart(t *testing.T) {
	n := startTempNode(t, map[string]string{"fake": goodProfileYAML("fake")}, config.Temp{})
	ctx := context.Background()
	_, err := n.client.Spawn(ctx, "fake", "test", "")
	require.NoError(t, err)
	n.stop(t)
	require.NoError(t, os.Remove(filepath.Join(n.stateDir, "temps.json")))
	n.run(t)

	_, ok := agentByName(t, n, "test")
	assert.False(t, ok)
	left := tempLeft(t, n)
	require.Len(t, left, 1)
	assert.Equal(t, "test", left[0].Name)
	assert.True(t, left[0].Running)
}

func tempLeft(t *testing.T, n *node) []apitypes.LeftJSON {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, n.url+"/v1/temp/left", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+n.token)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var out []apitypes.LeftJSON
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&out))
	return out
}

func readRecords(t *testing.T, n *node) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(n.stateDir, "temps.json"))
	if os.IsNotExist(err) {
		return ""
	}
	require.NoError(t, err)
	return string(b)
}

// TestAStoppedAgentTheOperatorLaunchedOutlivesARestartStopped: no session of
// it runs across the restart, so it is taken back stopped from its record,
// with its home, and starts again from there (ADR-0121 point 7). Its home is
// neither collected nor removed by the restart.
func TestAStoppedAgentTheOperatorLaunchedOutlivesARestartStopped(t *testing.T) {
	n := startTempNode(t, map[string]string{"fake": goodProfileYAML("fake")}, config.Temp{})
	ctx := context.Background()
	_, err := n.client.Spawn(ctx, "fake", "test", "")
	require.NoError(t, err)
	require.NoError(t, n.client.AgentAction(ctx, "test", "stop"))

	n.restart(t)

	a, ok := agentByName(t, n, "test")
	require.True(t, ok, "it is an agent of the node again")
	assert.Equal(t, "stopped", a.State)
	assert.Empty(t, tempLeft(t, n), "nothing is left by the restart")
	hs, err := n.client.Harvests(ctx)
	require.NoError(t, err)
	assert.Empty(t, hs, "nothing was collected")

	rep, err := n.client.Post(ctx, "human", "back", "name", "test")
	require.NoError(t, err)
	assert.True(t, rep.Results[0].Launched, "the next message starts it again")
	assert.Equal(t, "echo: [human]: back", n.next(t).Text)
}
