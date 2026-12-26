package daemon

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

// mcpPost sends one MCP request as token, on session when it is not empty, and
// returns the status and body pao answered with.
func mcpPost(t *testing.T, url, token, session, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest("POST", url+"/mcp", strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+token)
	if session != "" {
		req.Header.Set("Mcp-Session-Id", session)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, strings.TrimSpace(string(b))
}

// An adopted agent keeps its token, but the MCP session it opened lived only in
// the old process: a call on it is refused as a session pao does not know. A
// client that opens a new session with the same token is served.
func TestAnAdoptedAgentsMCPSessionDoesNotOutliveTheRestartButItsTokenDoes(t *testing.T) {
	n := startNode(t, map[string]string{"a": ""})
	ctx := context.Background()
	_, err := n.client.Post(ctx, "human", "hi", "name", "a")
	require.NoError(t, err)
	n.next(t)
	pid := panePID(t, n, "a")
	token := agentToken(t, n, "a")

	cs := mcpSession(t, n, token)
	_, err = cs.ListTools(ctx, nil)
	require.NoError(t, err, "the agent's session is served before the restart")
	old := cs.ID()
	require.NotEmpty(t, old, "pao serves MCP with sessions")

	n.restartInPlace(t)
	require.Equal(t, pid, panePID(t, n, "a"), "the agent was adopted, not started again")

	_, err = cs.ListTools(ctx, nil)
	require.Error(t, err, "a call on the session opened before the restart fails")
	assert.ErrorIs(t, err, mcp.ErrSessionMissing, "as a session the server no longer has")

	status, body := mcpPost(t, n.url, token, old, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	assert.Equal(t, http.StatusNotFound, status)
	assert.Equal(t, "session not found", body)

	fresh := mcpSession(t, n, token)
	_, err = fresh.ListTools(ctx, nil)
	assert.NoError(t, err, "a new session with the same token is served")
}

// staleOnNode is whether the node's agent JSON marks the named agent stale.
func staleOnNode(t *testing.T, n *node, name string) bool {
	t.Helper()
	a, ok := nodeAgent(t, n, name)
	require.True(t, ok, "no agent %q on the node", name)
	return a.Stale
}

// A configured agent taken back after a restart is marked stale, the operator
// is told, and the mark stays while its calls come on the old session. pao
// starting it again clears it.
func TestAnAgentTakenBackAfterARestartIsStaleUntilPaoStartsItAgain(t *testing.T) {
	n := startNode(t, map[string]string{"a": "", "b": ""})
	ctx := context.Background()
	_, err := n.client.Post(ctx, "human", "hi", "name", "a")
	require.NoError(t, err)
	n.next(t)
	cs := mcpSession(t, n, agentToken(t, n, "a"))
	_, err = cs.ListTools(ctx, nil)
	require.NoError(t, err)
	assert.False(t, staleOnNode(t, n, "a"), "an agent pao started is not stale")

	n.restartInPlace(t)

	assert.True(t, staleOnNode(t, n, "a"), "taken back, it is marked stale")
	assert.False(t, staleOnNode(t, n, "b"), "an agent that was not running is not")
	_, err = cs.ListTools(ctx, nil)
	require.ErrorIs(t, err, mcp.ErrSessionMissing)
	assert.True(t, staleOnNode(t, n, "a"), "a call on the old session leaves it marked")

	require.NoError(t, n.client.AgentAction(ctx, "a", "restart"))
	assert.False(t, staleOnNode(t, n, "a"), "started again by pao, its link is new")

	notices := strings.Join(noticesAfterStop(t, n), "\n")
	assert.Contains(t, notices, "its link to pao's tools was held by the old process")
	assert.Contains(t, notices, "until it is restarted: a.", "the operator is told which agent")
}

// An agent taken back that reaches pao on a new session is no longer stale.
func TestAnAgentTakenBackIsNoLongerStaleOnceItReachesPaoOnANewSession(t *testing.T) {
	n := startNode(t, map[string]string{"a": ""})
	ctx := context.Background()
	_, err := n.client.Post(ctx, "human", "hi", "name", "a")
	require.NoError(t, err)
	n.next(t)
	token := agentToken(t, n, "a")

	n.restart(t)
	require.True(t, staleOnNode(t, n, "a"))

	status, _ := mcpPost(t, n.url, token, "no-such-session", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	require.Equal(t, http.StatusNotFound, status)
	assert.True(t, staleOnNode(t, n, "a"), "a request pao refuses clears nothing")

	_, err = mcpSession(t, n, token).ListTools(ctx, nil)
	require.NoError(t, err)
	assert.False(t, staleOnNode(t, n, "a"), "the agent holds a link to this run of pao")
}

// A temporary agent taken back is marked stale in the temporary agents' list,
// apart from its idle or unused flag.
func TestATemporaryAgentTakenBackIsStaleApartFromItsFlag(t *testing.T) {
	n := startTempNode(t, map[string]string{"fake": goodProfileYAML("fake")}, config.Temp{})
	ctx := context.Background()
	_, err := n.client.Spawn(ctx, "fake", "tmp-a", "")
	require.NoError(t, err)
	a, ok := agentByName(t, n, "tmp-a")
	require.True(t, ok)
	assert.False(t, a.Stale)

	n.restart(t)

	a, ok = agentByName(t, n, "tmp-a")
	require.True(t, ok)
	assert.True(t, a.Stale, "taken back, it is marked stale")
	assert.Equal(t, "active", a.Flag, "its flag is its own")
	assert.True(t, staleOnNode(t, n, "tmp-a"), "and the node's agent JSON says so too")
}
