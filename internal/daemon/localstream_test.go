package daemon

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func appendLine(t *testing.T, n *node, agent, line string) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(n.dir, "transcripts", agent+".jsonl"), os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	_, err = f.WriteString(line + "\n")
	require.NoError(t, err)
}

func quiet(t *testing.T, n *node, d time.Duration, why string) {
	t.Helper()
	select {
	case m := <-n.events:
		t.Fatalf("%s: got %q", why, m.Text)
	case <-time.After(d):
	}
}

func TestTheOperatorSetsTheLevelAndPausesTheViewOfAnAgentOnThisNode(t *testing.T) {
	n := startNode(t, map[string]string{"bee": ""})
	ctx := context.Background()
	_, err := n.client.Post(ctx, "human", "wake up", "name", "bee")
	require.NoError(t, err)
	assert.Equal(t, "echo: [human]: wake up", n.next(t).Text)

	appendLine(t, n, "bee", `{"type":"assistant","uuid":"tc1","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"ls"}}]}}`)
	quiet(t, n, 400*time.Millisecond, "a tool call is level 2, the node shows level 1")

	require.NoError(t, n.client.SetStream(ctx, "bee", "local", 2))
	appendLine(t, n, "bee", `{"type":"assistant","uuid":"tc2","message":{"role":"assistant","content":[{"type":"tool_use","id":"t2","name":"Bash","input":{"command":"pwd"}}]}}`)
	assert.Contains(t, n.next(t).Text, "tool Bash", "at level 2 the tool call is shown")

	require.NoError(t, n.client.View(ctx, "bee", "pause", 0, 0))
	_, err = n.client.Post(ctx, "human", "while paused", "name", "bee")
	require.NoError(t, err)
	quiet(t, n, 400*time.Millisecond, "paused")
	require.NoError(t, n.client.View(ctx, "bee", "resume", 0, 0))
	assert.Equal(t, "echo: [human]: while paused", n.next(t).Text, "what the pause held arrives on resume")

	require.NoError(t, n.client.View(ctx, "bee", "backtrack", 2, 5))
	bt := n.next(t)
	assert.Equal(t, "pao", bt.Sender)
	assert.Contains(t, bt.Text, "tool Bash")
	assert.Contains(t, bt.Text, "echo: [human]: wake up")
}

func TestTheOperatorsStreamAndViewRequestsAreRefusedWithAReason(t *testing.T) {
	n := startNode(t, map[string]string{"bee": ""})
	ctx := context.Background()
	for _, c := range []struct {
		name string
		err  error
		code string
	}{
		{"no agent", n.client.SetStream(ctx, "ghost", "local", 1), "404"},
		{"no channel", n.client.SetStream(ctx, "bee", "nowhere", 1), "400"},
		{"no level", n.client.View(ctx, "bee", "backtrack", 0, 0), "400"},
		{"no such agent view", n.client.View(ctx, "ghost", "pause", 0, 0), "404"},
		{"no such action", n.client.View(ctx, "bee", "rewind", 0, 0), "400"},
	} {
		require.Error(t, c.err, c.name)
		assert.Contains(t, c.err.Error(), c.code, c.name)
	}
}

func TestTheStreamRoutesNeedTheToken(t *testing.T) {
	n := startNode(t, map[string]string{"bee": ""})
	for _, c := range []struct{ method, path string }{{"PUT", "/v1/stream/bee"}, {"POST", "/v1/view/bee"}} {
		for _, auth := range []string{"", "Bearer wrong", token} {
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
