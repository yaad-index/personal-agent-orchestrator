package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func goodOAuth() *UpstreamOAuth {
	return &UpstreamOAuth{
		AuthURL:      "https://accounts.example/auth",
		TokenURL:     "https://oauth.example/token",
		Scopes:       []string{"https://api.example/auth/events"},
		ClientID:     "client-1",
		ClientSecret: "cal-client",
		RefreshToken: "cal-refresh",
	}
}

func TestAnUpstreamsOAuthCredentialIsChecked(t *testing.T) {
	tools := map[string]UpstreamTool{"q": {}}
	with := func(f func(o *UpstreamOAuth)) MCPUpstream {
		o := goodOAuth()
		f(o)
		return MCPUpstream{URL: "https://mcp.example", OAuth: o, Tools: tools}
	}
	for name, u := range map[string]MCPUpstream{
		"as given":            with(func(*UpstreamOAuth) {}),
		"a loopback redirect": with(func(o *UpstreamOAuth) { o.RedirectURL = "http://127.0.0.1:9000/cb" }),
		"localhost":           with(func(o *UpstreamOAuth) { o.RedirectURL = "http://localhost:9000/cb" }),
		"a loopback endpoint": with(func(o *UpstreamOAuth) { o.TokenURL = "http://127.0.0.1:9001/token" }),
		"per agent":           {URL: "https://mcp.example", PerAgent: true, OAuth: goodOAuth(), Tools: tools},
	} {
		assert.NoError(t, checkUpstreamWay(u), name)
	}
	for want, u := range map[string]MCPUpstream{
		"give oauth, secret or credential_env, only one":                       {URL: "https://mcp.example", Secret: "key", OAuth: goodOAuth()},
		"give oauth, secret or credential_env, only one ":                      {URL: "https://mcp.example", CredentialEnv: "T", OAuth: goodOAuth()},
		"oauth is for an HTTP server":                                          {Command: []string{"server"}, OAuth: goodOAuth()},
		"oauth: auth_url must be an https URL":                                 with(func(o *UpstreamOAuth) { o.AuthURL = "http://accounts.example/auth" }),
		"oauth: token_url must be an https URL":                                with(func(o *UpstreamOAuth) { o.TokenURL = "" }),
		"oauth: client_id must be given":                                       with(func(o *UpstreamOAuth) { o.ClientID = "" }),
		"oauth: client_secret must name":                                       with(func(o *UpstreamOAuth) { o.ClientSecret = "" }),
		"oauth: refresh_token must name":                                       with(func(o *UpstreamOAuth) { o.RefreshToken = "Bad Name" }),
		"oauth: client_secret and refresh_token must be two secrets":           with(func(o *UpstreamOAuth) { o.RefreshToken = o.ClientSecret }),
		"oauth: scopes must name at least one scope":                           with(func(o *UpstreamOAuth) { o.Scopes = nil }),
		"oauth: scopes must name at least one scope ":                          with(func(o *UpstreamOAuth) { o.Scopes = []string{"a b"} }),
		"oauth: redirect_url must be an http address on this host's loopback":  with(func(o *UpstreamOAuth) { o.RedirectURL = "https://localhost/cb" }),
		"oauth: redirect_url must be an http address on this host's loopback ": with(func(o *UpstreamOAuth) { o.RedirectURL = "http://pao.example/cb" }),
	} {
		err := checkUpstreamWay(u)
		require.Error(t, err, want)
		assert.Contains(t, err.Error(), strings.TrimSpace(want))
	}
}

func TestAnOAuthCredentialsSecretsExistAreOneServersAndTheRefreshTokenIsAFile(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "v")
	require.NoError(t, os.WriteFile(f, []byte("v"), 0o600))
	base := "node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n"
	secrets := "secrets:\n  - name: cal-client\n    env: CAL_CLIENT\n  - name: cal-refresh\n    file: " + f +
		"\n  - name: two-client\n    env: TWO_CLIENT\n  - name: env-refresh\n    env: ENV_REFRESH\n  - name: inj\n    file: " + f + "\n    inject: {hosts: [api.acme.example], env: INJ}\n"
	upstream := func(name, client, refresh string) string {
		return "  - name: " + name + "\n    url: https://" + name + ".example\n    tools: {q: {}}\n    oauth:\n" +
			"      auth_url: https://accounts.example/auth\n      token_url: https://oauth.example/token\n" +
			"      scopes: [events]\n      client_id: c1\n      client_secret: " + client + "\n      refresh_token: " + refresh + "\n"
	}
	load := func(ups string) (*Config, error) {
		path := filepath.Join(t.TempDir(), "pao.yaml")
		write(t, path, base+secrets+"mcp_upstreams:\n"+ups)
		require.NoError(t, os.MkdirAll(filepath.Join(filepath.Dir(path), "profiles"), 0o755))
		return Load(path)
	}
	cfg, err := load(upstream("cal", "cal-client", "cal-refresh"))
	require.NoError(t, err)
	assert.Equal(t, []string{"events"}, cfg.Orchestrator.MCPUpstreams[0].OAuth.Scopes)
	for want, ups := range map[string]string{
		`no secret named "missing" is configured`:                           upstream("cal", "missing", "cal-refresh"),
		`no secret named "missing" is configured `:                          upstream("cal", "cal-client", "missing"),
		`secret "inj" is injected through the egress proxy`:                 upstream("cal", "inj", "cal-refresh"),
		`oauth refresh_token "env-refresh" must be a secret held in a file`: upstream("cal", "cal-client", "env-refresh"),
		`secret "cal-refresh" is already the credential of server "cal"`:    upstream("cal", "cal-client", "cal-refresh") + upstream("two", "two-client", "cal-refresh"),
	} {
		_, err := load(ups)
		require.Error(t, err, want)
		assert.Contains(t, err.Error(), strings.TrimSpace(want))
	}
	_, err = load(upstream("cal", "cal-client", "cal-refresh") + "  - name: two\n    url: https://two.example\n    secret: cal-client\n    tools: {q: {}}\n")
	require.Error(t, err)
	assert.Contains(t, err.Error(), `secret "cal-client" is already the credential of server "cal"`, "a plain secret and an oauth one are bound alike")

	o := Orchestrator{MCPUpstreams: []MCPUpstream{{Name: "cal", OAuth: goodOAuth()}, {Name: "two"}}}
	assert.True(t, o.BoundToUpstream("cal-client"), "no task may name a client secret")
	assert.True(t, o.BoundToUpstream("cal-refresh"), "nor a refresh token")
	assert.False(t, o.BoundToUpstream("other"))
}
