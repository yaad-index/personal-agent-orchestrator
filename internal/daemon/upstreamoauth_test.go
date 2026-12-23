package daemon

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

func TestAnUpstreamsOAuthSecretsAreReadFromTheNodesAndTheRefreshTokenWrittenToItsFile(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "refresh")
	require.NoError(t, os.WriteFile(file, []byte("refresh-1\n"), 0o600))
	oa := config.UpstreamOAuth{ClientSecret: "client", RefreshToken: "refresh"}
	o := config.Orchestrator{
		Secrets:      []config.Secret{{Name: "client", Env: "CLIENT"}, {Name: "refresh", File: file}},
		MCPUpstreams: []config.MCPUpstream{{Name: "ev", URL: "https://mcp.example", OAuth: &oa}},
	}
	sec := upstreamOAuth(oa, o, map[string]string{"client": "client-value"})

	v, err := sec.ClientSecret()
	require.NoError(t, err)
	assert.Equal(t, "client-value", v, "from the value read at start")
	v, err = sec.RefreshToken()
	require.NoError(t, err)
	assert.Equal(t, "refresh-1\n", v)

	require.NoError(t, sec.SaveRefreshToken("refresh-2"))
	b, err := os.ReadFile(file)
	require.NoError(t, err)
	assert.Equal(t, "refresh-2\n", string(b))
	v, err = sec.RefreshToken()
	require.NoError(t, err)
	assert.Equal(t, "refresh-2\n", v, "read afresh from the file it was written to")

	has := taskHasSecret(fixed(o))
	assert.False(t, has("client"), "no task may name either")
	assert.False(t, has("refresh"))
}

func TestAnUpstreamWithAnOAuthCredentialAsksItsTokenEndpoint(t *testing.T) {
	var asked atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
	}))
	t.Cleanup(ts.Close)
	dir := t.TempDir()
	file := filepath.Join(dir, "refresh")
	require.NoError(t, os.WriteFile(file, []byte("refresh-1\n"), 0o600))
	oa := config.UpstreamOAuth{TokenURL: ts.URL, ClientID: "c", ClientSecret: "client", RefreshToken: "refresh", Scopes: []string{"s"}}
	u := config.MCPUpstream{Name: "ev", URL: "http://127.0.0.1:1/mcp", OAuth: &oa, Tools: map[string]config.UpstreamTool{"q": {}}}
	o := config.Orchestrator{Secrets: []config.Secret{{Name: "client", Env: "CLIENT"}, {Name: "refresh", File: file}}, MCPUpstreams: []config.MCPUpstream{u}}

	srv := upstreamServer(u, o, map[string]string{"client": "client-value"})
	t.Cleanup(func() { _ = srv.Close() })
	_, _, err := srv.Tools(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "pao upstream authorize")
	assert.Equal(t, int32(1), asked.Load(), "the access token is asked for with the refresh token")
}
