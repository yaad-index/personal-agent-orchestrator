package egress

import (
	"bytes"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/proxy"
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
	l := AccountLogins{Config: loginConfig(t), Home: t.TempDir()}
	r, ok := l.rule(core.Profile{Name: "a", Backend: "claude-code", Account: "sub"})
	require.True(t, ok)
	assert.Equal(t, core.InjectRule{Secret: "claude-login", Hosts: []string{"api.anthropic.com"}, Env: "CLAUDE_CODE_OAUTH_TOKEN"}, r)
	for _, account := range []string{"direct", "plain", "", "gone"} {
		_, ok := l.rule(core.Profile{Name: "a", Backend: "claude-code", Account: account})
		assert.False(t, ok, account)
	}

	e := &Plane{secrets: []config.Secret{{Name: "tool", Tags: []string{"tools"}, Inject: &config.SecretInject{Hosts: []string{"tool.test"}, Env: "T"}}}, login: l.rule}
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
	l := AccountLogins{Config: loginConfig(t), Home: t.TempDir()}
	secret, env, host, ok := l.Direct(core.Profile{Name: "a", Backend: "claude-code", Account: "direct"})
	require.True(t, ok)
	assert.Equal(t, []string{"direct-login", "CLAUDE_CODE_OAUTH_TOKEN", "api.anthropic.com"}, []string{secret, env, host})
	for _, account := range []string{"sub", "plain", ""} {
		_, _, _, ok := l.Direct(core.Profile{Account: account})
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
	l := AccountLogins{Config: loginConfig(t), Home: home}
	p := core.Profile{Name: "a", Backend: "claude-code", Account: "sub", Workdir: t.TempDir()}
	login, err := l.Check(p)
	assert.True(t, login)
	assert.NoError(t, err)

	require.NoError(t, os.MkdirAll(filepath.Join(home, ".claude"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(home, ".claude", ".credentials.json"), []byte("{}"), 0o600))
	login, err = l.Check(p)
	assert.True(t, login)
	assert.ErrorContains(t, err, `account "sub"'s agents are given its login token, so none may hold another credential`)
	assert.ErrorContains(t, err, "holds an interactive login")

	login, err = l.Check(core.Profile{Name: "b", Backend: "claude-code", Account: "plain"})
	assert.False(t, login, "an account with no login is not checked")
	assert.NoError(t, err)

	_, err = l.Check(core.Profile{Name: "c", Backend: "elsewhere", Account: "sub"})
	assert.ErrorContains(t, err, `backend "elsewhere" cannot be given`)

	clean := AccountLogins{Config: loginConfig(t), Home: t.TempDir()}
	for _, cmd := range []string{"ANTHROPIC_API_KEY=k claude", "env ANTHROPIC_BASE_URL=x claude", "export CLAUDE_CODE_USE_BEDROCK; claude"} {
		q := core.Profile{Name: "d", Backend: "claude-code", Account: "sub", Startup: core.Startup{Command: cmd}}
		_, err := clean.Check(q)
		assert.ErrorContains(t, err, `agent "d"'s startup command names`, cmd)
	}
	q := core.Profile{Name: "d", Backend: "claude-code", Account: "sub", Startup: core.Startup{Command: "MY_ANTHROPIC_API_KEY_NOTE=1 claude"}}
	_, err = clean.Check(q)
	assert.NoError(t, err, "a longer name that only contains one is not it")
}

// An account's login is resolved for the proxy alone: never for a run, a task
// or a file-held secret (ADR-0111 point 2).
func TestAnAccountsLoginIsResolvedOnlyForTheProxy(t *testing.T) {
	o := loginConfig(t)
	fromEnv := map[string]string{"tool": "tool-value"}
	_, err := ResolveSecret(o, fromEnv)("claude-login")
	assert.ErrorContains(t, err, `no secret named "claude-login" is configured`)
	v, err := ProxySecret(o, fromEnv)("claude-login")
	require.NoError(t, err)
	assert.Equal(t, "sk-real-login-token\n", string(v))
	v, err = ProxySecret(o, fromEnv)("tool")
	require.NoError(t, err)
	assert.Equal(t, "tool-value", string(v), "the other secrets as before")
	assert.False(t, o.ForAgents("claude-login"), "no task names it")
}

// A host that refuses a secret pao put in is told once, an account's login by
// the account and what to do, and told again once it is accepted.
func TestARefusedSecretIsToldOnceAndItsAcceptanceAgain(t *testing.T) {
	var told []string
	r := &refusals{o: loginConfig(t), tell: func(_, s string) { told = append(told, s) }}
	r.answered(proxy.Answer{Agent: "a", Secret: "claude-login", Host: "api.anthropic.com", Status: http.StatusOK})
	assert.Empty(t, told)
	r.answered(proxy.Answer{Agent: "a", Secret: "claude-login", Host: "api.anthropic.com", Status: http.StatusUnauthorized})
	r.answered(proxy.Answer{Agent: "b", Secret: "claude-login", Host: "api.anthropic.com", Status: http.StatusUnauthorized})
	require.Len(t, told, 1, "once, however many calls are refused")
	assert.Contains(t, told[0], `Account "sub"'s login token was refused by api.anthropic.com (HTTP 401), on a call of agent a`)
	assert.Contains(t, told[0], "Run `claude setup-token`, put the new token in secret \"claude-login\"")
	r.answered(proxy.Answer{Agent: "a", Secret: "claude-login", Host: "api.anthropic.com", Status: http.StatusTooManyRequests})
	r.answered(proxy.Answer{Agent: "a", Secret: "claude-login", Host: "api.anthropic.com", Status: http.StatusForbidden})
	assert.Len(t, told, 1, "another error is not an acceptance")
	r.answered(proxy.Answer{Agent: "a", Secret: "claude-login", Host: "api.anthropic.com", Status: http.StatusOK})
	require.Len(t, told, 2)
	assert.Equal(t, `Account "sub"'s login token is accepted by api.anthropic.com again.`, told[1])

	r.answered(proxy.Answer{Agent: "a", Secret: "tool", Host: "tool.test", Status: http.StatusUnauthorized})
	require.Len(t, told, 3)
	assert.Equal(t, `Secret "tool" was refused by tool.test (HTTP 401), on a call of agent a: it may have expired or been revoked.`, told[2])
	r.answered(proxy.Answer{Agent: "a", Secret: "tool", Host: "tool.test", Status: http.StatusNoContent})
	assert.Equal(t, `Secret "tool" is accepted by tool.test again.`, told[3])
}

// An account's login expiry is told from 30 days ahead, and once past it.
func TestALoginsExpiryIsToldAheadOfTime(t *testing.T) {
	o := loginConfig(t)
	issued := time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)
	ends := issued.Add(365 * 24 * time.Hour)
	assert.Empty(t, loginExpiries(config.Loader{}, o, issued.Add(24*time.Hour)))
	assert.Empty(t, loginExpiries(config.Loader{}, o, ends.Add(-31*24*time.Hour)))
	got := loginExpiries(config.Loader{}, o, ends.Add(-30*24*time.Hour))
	require.Len(t, got, 2, "each account with a login, in either delivery; the one with none has none")
	assert.Equal(t, `Account "sub"'s login token, issued 2026-12-19, expires about 2027-12-19, in 30 days. Run `+"`claude setup-token`"+`, put the new token in secret "claude-login", set the account's login issued day, and restart its agents.`, got[0].text)
	assert.Equal(t, core.NoticeLoginExpiring, got[0].kind)
	got = loginExpiries(config.Loader{}, o, ends)
	require.Len(t, got, 2)
	assert.Equal(t, core.NoticeLoginFailed, got[0].kind)
	assert.Contains(t, got[0].text, `Account "sub"'s login token, issued 2026-12-19, expired about 2027-12-19.`)
}

func TestRenewalUsesTheAccountReaderCommand(t *testing.T) {
	const tail = ` the new token in secret "login", set the account's login issued day, and restart its agents.`
	assert.Equal(t, "Run `example renew`, put"+tail, renewal(&backend.Login{RenewCommand: "example renew"}, "login"))
	assert.Equal(t, "Put"+tail, renewal(&backend.Login{}, "login"))
}

// A Git push that sends the token as Bearer to a host that takes it only as
// Basic is refused, then pushes with Basic: the secret works, so no one is told,
// and the refusal of the form is logged with its method and path (#1059).
func TestARefusalOfTheFormASecretWasSentInIsNotToldAndIsLoggedWithItsRequest(t *testing.T) {
	var logs bytes.Buffer
	was := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(was) })
	var told []string
	r := &refusals{o: loginConfig(t), tell: func(_, s string) { told = append(told, s) }}
	refs := proxy.Answer{Agent: "a", Secret: "forge_github", Host: "github.com", Method: http.MethodGet, Path: "/o/r.git/info/refs"}
	bearer := refs
	bearer.Status, bearer.FormRefused = http.StatusUnauthorized, true
	r.answered(bearer)
	basic := refs
	basic.Status = http.StatusOK
	r.answered(basic)
	pack := basic
	pack.Method, pack.Path = http.MethodPost, "/o/r.git/git-receive-pack"
	r.answered(pack)
	assert.Empty(t, told, "the secret was never refused")
	assert.Contains(t, logs.String(), `level=INFO msg="egress: a host refused the form a secret was sent in, not the secret"`)
	assert.Contains(t, logs.String(), "method=GET path=/o/r.git/info/refs status=401")

	refused := refs
	refused.Method, refused.Path, refused.Status = http.MethodPost, "/o/r.git/git-receive-pack", http.StatusUnauthorized
	r.answered(refused)
	require.Len(t, told, 1, "a 401 to the form the host asks for is a refusal")
	assert.Contains(t, logs.String(), `level=WARN msg="egress: a host refused a secret pao put in" agent=a secret=forge_github host=github.com method=POST path=/o/r.git/git-receive-pack status=401`)
}
