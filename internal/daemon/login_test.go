package daemon

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// loginConfig has account "sub" whose login is delivered at the proxy,
// "direct" whose login is given its agents, and "plain" with none.
func loginConfig(t *testing.T) config.Orchestrator {
	t.Helper()
	yes := true
	file := filepath.Join(t.TempDir(), "login")
	require.NoError(t, os.WriteFile(file, []byte("sk-real-login-token\n"), 0o600))
	direct := filepath.Join(t.TempDir(), "direct-login")
	require.NoError(t, os.WriteFile(direct, []byte("sk-direct-login-token\n"), 0o600))
	return config.Orchestrator{
		Secrets: []config.Secret{{Name: "claude-login", File: file}, {Name: "direct-login", File: direct}, {Name: "tool", Env: "PAO_TOOL"}},
		Accounts: []config.Account{
			{Name: "sub", Metered: &yes, Reader: "claude-subscription", Login: &config.AccountLogin{Secret: "claude-login", Deliver: config.LoginProxy, Issued: "2026-12-19"}},
			{Name: "direct", Metered: &yes, Reader: "claude-subscription", Login: &config.AccountLogin{Secret: "direct-login", Deliver: config.LoginDirect, Issued: "2026-12-19"}},
			{Name: "plain", Metered: &yes, Reader: "claude-subscription"},
		},
	}
}

// An account's login delivered at the proxy is filled into its own agents'
// calls to the model host and no one else's, with no tags: drawing on the
// account is the grant (ADR-0111 point 4).
func TestAnAccountsLoginIsItsOwnAgentsRule(t *testing.T) {
	l := accountLogins{o: loginConfig(t), home: t.TempDir()}
	r, ok := l.rule(core.Profile{Name: "a", Backend: "claude-code", Account: "sub"})
	require.True(t, ok)
	assert.Equal(t, core.InjectRule{Secret: "claude-login", Hosts: []string{"api.anthropic.com"}, Env: "CLAUDE_CODE_OAUTH_TOKEN"}, r)
	for _, account := range []string{"direct", "plain", "", "gone"} {
		_, ok := l.rule(core.Profile{Name: "a", Backend: "claude-code", Account: account})
		assert.False(t, ok, account)
	}

	e := &egressPlane{secrets: []config.Secret{{Name: "tool", Tags: []string{"tools"}, Inject: &config.SecretInject{Hosts: []string{"tool.test"}, Env: "T"}}}, login: l.rule}
	assert.Len(t, e.rulesFor(core.Profile{Name: "a", Account: "sub", Tags: []string{"tools"}}), 2, "the node's rule its tag carries, and its account's login")
	assert.Len(t, e.rulesFor(core.Profile{Name: "b", Account: "plain", Tags: []string{"tools"}}), 1)
	assert.Equal(t, []core.InjectRule{r}, e.rulesFor(core.Profile{Name: "a", Account: "sub"}), "with no tag for the node's secret, only its own login")
	assert.Equal(t, []string{"pass.test"}, passLess([]string{"api.anthropic.com", "pass.test"}, e.rulesFor(core.Profile{Account: "sub"})), "the injected model host is no longer a tunnel")
	assert.Equal(t, []string{"api.anthropic.com", "pass.test"}, passLess([]string{"api.anthropic.com", "pass.test"}, e.rulesFor(core.Profile{Account: "direct"})),
		"a login delivered directly leaves the model host a tunnel for a confined agent")
}

// An account's login delivered directly is given its agents, and an
// unconfined one reaches the model host with pao out of the connection
// (ADR-0111 point 3).
func TestADirectLoginIsGivenAndKeepsPaoOutOfTheConnection(t *testing.T) {
	l := accountLogins{o: loginConfig(t), home: t.TempDir()}
	secret, env, host, ok := l.direct(core.Profile{Name: "a", Backend: "claude-code", Account: "direct"})
	require.True(t, ok)
	assert.Equal(t, []string{"direct-login", "CLAUDE_CODE_OAUTH_TOKEN", "api.anthropic.com"}, []string{secret, env, host})
	for _, account := range []string{"sub", "plain", ""} {
		_, _, _, ok := l.direct(core.Profile{Account: account})
		assert.False(t, ok, account)
		assert.Empty(t, l.directHosts(core.Profile{Account: account}), account)
	}
	assert.Equal(t, []string{"api.anthropic.com"}, l.directHosts(core.Profile{Account: "direct"}))

	assert.Equal(t, []string{"A=1", "NO_PROXY=localhost,api.anthropic.com", "no_proxy=api.anthropic.com"}, withNoProxy([]string{"A=1", "NO_PROXY=localhost"}, []string{"api.anthropic.com"}))
	assert.Equal(t, []string{"NO_PROXY=x", "no_proxy=x"}, withNoProxy([]string{"NO_PROXY=", "no_proxy="}, []string{"x"}))
	assert.Equal(t, []string{"A=1"}, withNoProxy([]string{"A=1"}, nil), "no hosts, nothing changed")
}

// An agent given its account's login does not start while its view holds
// another credential, or on a backend that cannot take a login at the proxy.
func TestAnAgentGivenALoginDoesNotStartBesideAnotherCredential(t *testing.T) {
	home := t.TempDir()
	l := accountLogins{o: loginConfig(t), home: home}
	p := core.Profile{Name: "a", Backend: "claude-code", Account: "sub", Workdir: t.TempDir()}
	login, err := l.check(p)
	assert.True(t, login)
	assert.NoError(t, err)

	require.NoError(t, os.MkdirAll(filepath.Join(home, ".claude"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(home, ".claude", ".credentials.json"), []byte("{}"), 0o600))
	login, err = l.check(p)
	assert.True(t, login)
	assert.ErrorContains(t, err, `account "sub"'s agents are given its login token, so none may hold another credential`)
	assert.ErrorContains(t, err, "holds an interactive login")

	login, err = l.check(core.Profile{Name: "b", Backend: "claude-code", Account: "plain"})
	assert.False(t, login, "an account with no login is not checked")
	assert.NoError(t, err)

	_, err = l.check(core.Profile{Name: "c", Backend: "elsewhere", Account: "sub"})
	assert.ErrorContains(t, err, `backend "elsewhere" cannot be given`)

	clean := accountLogins{o: loginConfig(t), home: t.TempDir()}
	for _, cmd := range []string{"ANTHROPIC_API_KEY=k claude", "env ANTHROPIC_BASE_URL=x claude", "export CLAUDE_CODE_USE_BEDROCK; claude"} {
		q := core.Profile{Name: "d", Backend: "claude-code", Account: "sub", Startup: core.Startup{Command: cmd}}
		_, err := clean.check(q)
		assert.ErrorContains(t, err, `agent "d"'s startup command names`, cmd)
	}
	q := core.Profile{Name: "d", Backend: "claude-code", Account: "sub", Startup: core.Startup{Command: "MY_ANTHROPIC_API_KEY_NOTE=1 claude"}}
	_, err = clean.check(q)
	assert.NoError(t, err, "a longer name that only contains one is not it")
}

// An account's login is resolved for the proxy alone: never for a run, a task
// or a file-held secret (ADR-0111 point 2).
func TestAnAccountsLoginIsResolvedOnlyForTheProxy(t *testing.T) {
	o := loginConfig(t)
	fromEnv := map[string]string{"tool": "tool-value"}
	_, err := resolveSecret(o, fromEnv)("claude-login")
	assert.ErrorContains(t, err, `no secret named "claude-login" is configured`)
	v, err := egressSecret(o, fromEnv)("claude-login")
	require.NoError(t, err)
	assert.Equal(t, "sk-real-login-token\n", string(v))
	v, err = egressSecret(o, fromEnv)("tool")
	require.NoError(t, err)
	assert.Equal(t, "tool-value", string(v), "the other secrets as before")
	assert.False(t, taskHasSecret(fixed(o))("claude-login"), "no task names it")
}

// A host that refuses a secret pao put in is told once, an account's login by
// the account and what to do, and told again once it is accepted.
func TestARefusedSecretIsToldOnceAndItsAcceptanceAgain(t *testing.T) {
	var told []string
	r := &refusals{o: loginConfig(t), tell: func(s string) { told = append(told, s) }}
	r.answered("a", "claude-login", "api.anthropic.com", http.StatusOK)
	assert.Empty(t, told)
	r.answered("a", "claude-login", "api.anthropic.com", http.StatusUnauthorized)
	r.answered("b", "claude-login", "api.anthropic.com", http.StatusUnauthorized)
	require.Len(t, told, 1, "once, however many calls are refused")
	assert.Contains(t, told[0], `Account "sub"'s login token was refused by api.anthropic.com (HTTP 401), on a call of agent a`)
	assert.Contains(t, told[0], "Run `claude setup-token`, put the new token in secret \"claude-login\"")
	r.answered("a", "claude-login", "api.anthropic.com", http.StatusTooManyRequests)
	r.answered("a", "claude-login", "api.anthropic.com", http.StatusForbidden)
	assert.Len(t, told, 1, "another error is not an acceptance")
	r.answered("a", "claude-login", "api.anthropic.com", http.StatusOK)
	require.Len(t, told, 2)
	assert.Equal(t, `Account "sub"'s login token is accepted by api.anthropic.com again.`, told[1])

	r.answered("a", "tool", "tool.test", http.StatusUnauthorized)
	require.Len(t, told, 3)
	assert.Equal(t, `Secret "tool" was refused by tool.test (HTTP 401), on a call of agent a: it may have expired or been revoked.`, told[2])
	r.answered("a", "tool", "tool.test", http.StatusNoContent)
	assert.Equal(t, `Secret "tool" is accepted by tool.test again.`, told[3])
}

// An account's login expiry is told from 30 days ahead, and once past it.
func TestALoginsExpiryIsToldAheadOfTime(t *testing.T) {
	o := loginConfig(t)
	issued := time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)
	ends := issued.Add(365 * 24 * time.Hour)
	assert.Empty(t, loginExpiries(o, issued.Add(24*time.Hour)))
	assert.Empty(t, loginExpiries(o, ends.Add(-31*24*time.Hour)))
	got := loginExpiries(o, ends.Add(-30*24*time.Hour))
	require.Len(t, got, 2, "each account with a login, in either delivery; the one with none has none")
	assert.Equal(t, `Account "sub"'s login token, issued 2026-12-19, expires about 2027-12-19, in 30 days. Run `+"`claude setup-token`"+`, put the new token in secret "claude-login", set the account's login issued day, and restart its agents.`, got[0])
	got = loginExpiries(o, ends)
	require.Len(t, got, 2)
	assert.Contains(t, got[0], `Account "sub"'s login token, issued 2026-12-19, expired about 2027-12-19.`)
}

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
	n := startNodeWith(t, map[string]string{"a": ""}, func(dir, _ string, cfg *config.Config) {
		script := filepath.Join(dir, "env-agent.sh")
		require.NoError(t, os.WriteFile(script, []byte(envAgent), 0o700))
		out = filepath.Join(dir, "agent-env")
		token := filepath.Join(dir, "login-token")
		require.NoError(t, os.WriteFile(token, []byte("sk-real-login-token\r\n"), 0o600))
		yes := true
		cfg.Orchestrator.Secrets = append(cfg.Orchestrator.Secrets, config.Secret{Name: "claude-login", File: token})
		cfg.Orchestrator.Accounts = []config.Account{{Name: "sub", Metered: &yes, Reader: "claude-subscription",
			Login: &config.AccountLogin{Secret: "claude-login", Deliver: deliver, Issued: time.Now().UTC().Format(config.LoginIssuedLayout)}}}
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

func TestRenewalUsesTheAccountReaderCommand(t *testing.T) {
	const tail = ` the new token in secret "login", set the account's login issued day, and restart its agents.`
	assert.Equal(t, "Run `example renew`, put"+tail, renewal(&backend.Login{RenewCommand: "example renew"}, "login"))
	assert.Equal(t, "Put"+tail, renewal(&backend.Login{}, "login"))
}
