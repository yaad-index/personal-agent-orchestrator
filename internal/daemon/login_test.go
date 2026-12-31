package daemon

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/egresstest"
)

// envAgent records the variables an account login touches, then waits as an
// agent does.
const envAgent = `printf '%s|%s|%s|%s\n' "${CLAUDE_CODE_OAUTH_TOKEN-unset}" "${ANTHROPIC_API_KEY-unset}" "${ANTHROPIC_BASE_URL-unset}" "${NO_PROXY-unset}" > "$OUT"
echo 'READY>'
while IFS= read -r line; do :; done
`

// startLoginNode starts a node whose agent "a" draws on account "sub", which
// has a login token delivered as deliver says, with home as the node user's
// home. It returns the node and the file the agent records its variables in.
func startLoginNode(t *testing.T, home, deliver string) (*node, string) {
	t.Helper()
	var out string
	n := startNodeWith(t, map[string]string{"a": ""}, func(dir, _ string, cfg *testConfig) {
		script := filepath.Join(dir, "env-agent.sh")
		require.NoError(t, os.WriteFile(script, []byte(envAgent), 0o700))
		out = filepath.Join(dir, "agent-env")
		token := filepath.Join(dir, "login-token")
		require.NoError(t, os.WriteFile(token, []byte("sk-real-login-token\r\n"), 0o600))
		yes := true
		cfg.Orchestrator.Secrets = append(cfg.Orchestrator.Secrets, config.Secret{Name: "claude-login", File: token})
		cfg.Orchestrator.Accounts = []config.Account{{Name: "sub", Metered: &yes, Reader: "claude-subscription",
			Login: &config.AccountLogin{Secret: "claude-login", Deliver: deliver, Issued: time.Now().UTC().Format(config.LoginIssuedLayout)}}}
		assert.False(t, taskHasSecret(fixed(cfg.Orchestrator))("claude-login"), "no task names it")
		cfg.Profiles[0].Account = "sub"
		cfg.Profiles[0].Startup.Command = "env OUT=" + out + " sh " + script
	}, func(o *Options) { o.Home = home })
	return n, out
}

// agentVars starts a login node delivering as deliver says, with an API key
// and endpoint where the node runs, so every agent's pane would inherit them,
// and returns what agent "a" was started with: its login variable, its API
// key, its endpoint and its proxy exceptions.
func agentVars(t *testing.T, deliver string) []string {
	t.Helper()
	v, _ := agentVarsOn(t, deliver)
	return v
}

func agentVarsOn(t *testing.T, deliver string) ([]string, *node) {
	t.Helper()
	t.Setenv("ANTHROPIC_API_KEY", "k")
	t.Setenv("ANTHROPIC_BASE_URL", "https://elsewhere.test")
	n, out := startLoginNode(t, t.TempDir(), deliver)
	_, err := n.client.Post(context.Background(), "human", "hi", "name", "a")
	require.NoError(t, err)
	var got string
	require.Eventually(t, func() bool {
		b, err := os.ReadFile(out)
		got = string(b)
		return err == nil && len(got) > 0
	}, 10*time.Second, 20*time.Millisecond)
	parts := strings.Split(strings.TrimSpace(got), "|")
	require.Len(t, parts, 4, got)
	return parts, n
}

// A node starts an account login's agent, delivered at the proxy, holding
// only a placeholder, with the outranking variables unset (ADR-0111 points 4
// and 7).
func TestALoginAtTheProxyLeavesTheAgentAPlaceholder(t *testing.T) {
	egresstest.NeedSystemRoots(t)
	v := agentVars(t, config.LoginProxy)
	assert.True(t, strings.HasPrefix(v[0], "pao-placeholder-"), "the agent holds a placeholder: %q", v[0])
	assert.NotContains(t, v[0], "sk-real-login-token", "never the token")
	assert.Equal(t, []string{"unset", "unset"}, v[1:3], "the API key and endpoint it would inherit are dropped before it starts")
	assert.NotContains(t, v[3], "api.anthropic.com", "its model calls go through the proxy")
}

// A node starts an account login's agent, delivered directly, with the token
// itself, the outranking variables unset, and the model host out of its proxy
// (ADR-0111 point 3).
func TestADirectLoginGivesTheAgentTheTokenAndNoProxy(t *testing.T) {
	v, n := agentVarsOn(t, config.LoginDirect)
	assert.Equal(t, "sk-real-login-token", v[0], "the token, its file's line ending gone")
	cmds, err := exec.Command("tmux", "-L", n.sock, "list-panes", "-a", "-F", "#{pane_start_command}").Output()
	require.NoError(t, err)
	assert.NotEmpty(t, strings.TrimSpace(string(cmds)))
	assert.NotContains(t, string(cmds), "sk-real-login-token", "the session's command, which any local user can list, names only the token's file")
	assert.Equal(t, []string{"unset", "unset"}, v[1:3])
	assert.Contains(t, strings.Split(v[3], ","), "api.anthropic.com", "it dials the model host itself: %q", v[3])
}

// A node does not start an account login's agent while the node user's home
// holds an interactive login, which the agent would see and refresh.
func TestALoginAccountsAgentDoesNotStartBesideAnInteractiveLogin(t *testing.T) {
	home := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".claude"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(home, ".claude", ".credentials.json"), []byte("{}"), 0o600))
	n, out := startLoginNode(t, home, config.LoginDirect)
	_, _ = n.client.Post(context.Background(), "human", "hi", "name", "a")
	agents, err := n.client.Agents(context.Background())
	require.NoError(t, err)
	for _, a := range agents {
		if a.Name == "a" {
			assert.NotEqual(t, "running", a.State, "it is not started")
		}
	}
	time.Sleep(300 * time.Millisecond)
	assert.NoFileExists(t, out, "its command never ran")
}
