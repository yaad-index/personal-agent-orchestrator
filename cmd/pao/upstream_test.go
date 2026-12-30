package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// oauthNode is a node configuration with one upstream whose credential is an
// OAuth refresh token, the provider's token endpoint at tokenURL.
func oauthNode(t *testing.T, tokenURL string) (cfg, refreshFile string) {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "profiles"), 0o755))
	refreshFile = filepath.Join(dir, "cal-refresh")
	require.NoError(t, os.WriteFile(refreshFile, nil, 0o600))
	cfg = filepath.Join(dir, "pao.yaml")
	require.NoError(t, os.WriteFile(cfg, []byte("node: n1\nprofiles_dir: profiles\nstate_dir: state\ntoken_env: PAO_TOKEN\n"+
		"secrets:\n  - name: cal-client\n    env: CAL_CLIENT\n  - name: cal-refresh\n    file: cal-refresh\n"+
		"mcp_upstreams:\n  - name: cal\n    url: https://mcp.example/mcp\n    tools: {list: {}}\n    oauth:\n"+
		"      auth_url: https://accounts.example/auth\n      token_url: "+tokenURL+"\n      scopes: [events]\n"+
		"      client_id: c1\n      client_secret: cal-client\n      refresh_token: cal-refresh\n"+
		"  - name: plain\n    url: https://plain.example/mcp\n    tools: {list: {}}\n"), 0o600))
	return cfg, refreshFile
}

func TestTheOperatorAuthorizesAnUpstreamAndItsRefreshTokenIsWrittenToItsFile(t *testing.T) {
	var code, verifier string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseForm())
		code, verifier = r.PostForm.Get("code"), r.PostForm.Get("code_verifier")
		assert.Equal(t, "client-secret-from-env", r.PostForm.Get("client_secret"))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "a1", "token_type": "Bearer", "expires_in": 3600, "refresh_token": "refresh-from-provider-77"})
	}))
	t.Cleanup(ts.Close)
	cfg, refreshFile := oauthNode(t, ts.URL+"/token")
	// A broken default skills source must leave authorization available.
	require.NoError(t, os.Mkdir(filepath.Join(filepath.Dir(cfg), "skills"), 0o755))

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	env := func(k string) string {
		if k == "CAL_CLIENT" {
			return "client-secret-from-env"
		}
		return ""
	}
	go func() {
		done <- UpstreamAuthorizeCmd{Config: cfg, Server: "cal"}.run(context.Background(), inR, outW, env)
		_ = outW.Close()
	}()
	var printed strings.Builder
	sc := bufio.NewScanner(outR)
	var link *url.URL
	for sc.Scan() {
		line := sc.Text()
		printed.WriteString(line + "\n")
		if strings.HasPrefix(line, "https://accounts.example/auth?") {
			var err error
			link, err = url.Parse(line)
			require.NoError(t, err)
		}
		if strings.HasPrefix(line, "Your browser then lands") {
			break
		}
	}
	require.NotNil(t, link, "the consent link is printed")
	landed := "http://localhost:8976/callback?code=the-code&state=" + url.QueryEscape(link.Query().Get("state"))
	_, err := io.WriteString(inW, landed+"\n")
	require.NoError(t, err)
	for sc.Scan() {
		printed.WriteString(sc.Text() + "\n")
	}
	require.NoError(t, <-done)

	assert.Equal(t, "the-code", code)
	assert.NotEmpty(t, verifier)
	b, err := os.ReadFile(refreshFile)
	require.NoError(t, err)
	assert.Equal(t, "refresh-from-provider-77\n", string(b))
	fi, err := os.Stat(refreshFile)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), fi.Mode().Perm())
	assert.Contains(t, printed.String(), "Authorized.")
	assert.NotContains(t, printed.String(), "refresh-from-provider-77", "the token is never printed")
	assert.NotContains(t, printed.String(), "client-secret-from-env")
}

func TestAuthorizingIsRefusedWhereThereIsNothingToAuthorize(t *testing.T) {
	cfg, refreshFile := oauthNode(t, "https://oauth.example/token")
	none := func(string) string { return "" }
	for want, c := range map[string]UpstreamAuthorizeCmd{
		`no upstream server named "ghost"`:         {Config: cfg, Server: "ghost"},
		`upstream "plain" has no oauth credential`: {Config: cfg, Server: "plain"},
		"variable CAL_CLIENT is empty here":        {Config: cfg, Server: "cal"},
	} {
		err := c.run(context.Background(), strings.NewReader(""), io.Discard, none)
		require.Error(t, err, want)
		assert.Contains(t, err.Error(), want)
	}
	env := func(string) string { return "s" }
	err := UpstreamAuthorizeCmd{Config: cfg, Server: "cal"}.run(context.Background(), strings.NewReader("http://localhost:8976/callback?code=x&state=forged\n"), io.Discard, env)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "state does not match")
	b, err := os.ReadFile(refreshFile)
	require.NoError(t, err)
	assert.Empty(t, b, "nothing is written for a wrong answer")
}
