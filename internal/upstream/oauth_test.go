package upstream

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

const (
	clientSecretValue = "client-secret-7f3a9c"
	refreshValue      = "refresh-token-1-b21e"
)

// tokenEndpoint is a provider's token endpoint. It gives access tokens
// at-1, at-2, … and records what each request carried.
type tokenEndpoint struct {
	url string

	mu        sync.Mutex
	seen      []url.Values
	expiresIn int
	// rotate, when set, is the refresh token given with the next answer.
	rotate string
	// refuse answers every request with this error code.
	refuse string
	// issued is the access tokens given, in order.
	issued []string
}

func newTokenEndpoint(t *testing.T) *tokenEndpoint {
	t.Helper()
	e := &tokenEndpoint{expiresIn: 3600}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseForm())
		e.mu.Lock()
		defer e.mu.Unlock()
		e.seen = append(e.seen, r.PostForm)
		w.Header().Set("Content-Type", "application/json")
		if e.refuse != "" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprintf(w, `{"error":%q,"error_description":"echoing %s"}`, e.refuse, r.PostForm.Get("refresh_token"))
			return
		}
		at := fmt.Sprintf("access-token-%d-c0de", len(e.issued)+1)
		e.issued = append(e.issued, at)
		answer := map[string]any{"access_token": at, "token_type": "Bearer", "expires_in": e.expiresIn}
		if e.rotate != "" {
			answer["refresh_token"] = e.rotate
			e.rotate = ""
		}
		_ = json.NewEncoder(w).Encode(answer)
	}))
	t.Cleanup(ts.Close)
	e.url = ts.URL + "/token"
	return e
}

func (e *tokenEndpoint) requests() []url.Values {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]url.Values(nil), e.seen...)
}

func (e *tokenEndpoint) valid(tok string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.issued) > 0 && e.issued[len(e.issued)-1] == tok
}

// oauthUpstream is an MCP server that takes the endpoint's latest access
// token, and whose echo tool says back what it is given.
type oauthUpstream struct {
	url   string
	calls atomic.Int32
	auths sync.Map
}

func newOAuthUpstream(t *testing.T, e *tokenEndpoint) *oauthUpstream {
	t.Helper()
	f := &oauthUpstream{}
	srv := mcp.NewServer(&mcp.Implementation{Name: "fake", Version: "1"}, nil)
	mcp.AddTool(srv, &mcp.Tool{Name: "echo", Description: "Says it back."}, func(_ context.Context, _ *mcp.CallToolRequest, a args) (*mcp.CallToolResult, any, error) {
		f.calls.Add(1)
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: a.Q}}}, nil, nil
	})
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		f.auths.Store(auth, true)
		if len(auth) < 7 || !e.valid(auth[7:]) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	f.url = ts.URL
	return f
}

func (f *oauthUpstream) presented() []string {
	var out []string
	f.auths.Range(func(k, _ any) bool {
		out = append(out, k.(string))
		return true
	})
	return out
}

func oauthConf(upstreamURL, tokenURL string) config.MCPUpstream {
	return config.MCPUpstream{Name: "cal", URL: upstreamURL, Tools: map[string]config.UpstreamTool{"echo": {}}, OAuth: &config.UpstreamOAuth{
		AuthURL: "https://accounts.example/auth", TokenURL: tokenURL, Scopes: []string{"events"},
		ClientID: "client-1", ClientSecret: "cal-client", RefreshToken: "cal-refresh",
	}}
}

// savedTokens is a refresh token's file, as the daemon keeps it.
type savedTokens struct {
	mu    sync.Mutex
	value string
	saves []string
	fail  error
}

func (s *savedTokens) secrets() OAuthSecrets {
	return OAuthSecrets{
		ClientSecret: fixed(clientSecretValue),
		RefreshToken: func() (string, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.value, nil },
		SaveRefreshToken: func(v string) error {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.fail != nil {
				return s.fail
			}
			s.saves = append(s.saves, v)
			s.value = v
			return nil
		},
	}
}

func echo(t *testing.T, s *Server, text string) (string, error) {
	t.Helper()
	res, err := s.Call(context.Background(), "echo", map[string]any{"q": text})
	if err != nil {
		return "", err
	}
	require.Len(t, res.Content, 1)
	return res.Content[0].(*mcp.TextContent).Text, nil
}

func newOAuthServer(t *testing.T, e *tokenEndpoint, f *oauthUpstream, saved *savedTokens) *Server {
	t.Helper()
	s := New(oauthConf(f.url, e.url), nil).WithOAuth(saved.secrets())
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestAnOAuthServerIsCalledWithAnAccessTokenGotWithTheRefreshToken(t *testing.T) {
	e := newTokenEndpoint(t)
	f := newOAuthUpstream(t, e)
	s := newOAuthServer(t, e, f, &savedTokens{value: refreshValue + "\n"})

	got, err := echo(t, s, "hello")
	require.NoError(t, err)
	assert.Equal(t, "hello", got)
	reqs := e.requests()
	require.Len(t, reqs, 1, "one access token serves while it is good")
	assert.Equal(t, "refresh_token", reqs[0].Get("grant_type"))
	assert.Equal(t, refreshValue, reqs[0].Get("refresh_token"), "read from its file, trimmed")
	assert.Equal(t, "client-1", reqs[0].Get("client_id"))
	assert.Equal(t, clientSecretValue, reqs[0].Get("client_secret"))
	assert.Equal(t, []string{"Bearer access-token-1-c0de"}, f.presented(), "the server sees the access token and nothing else of the credential")

	_, err = echo(t, s, "again")
	require.NoError(t, err)
	assert.Len(t, e.requests(), 1)
}

func TestAnAccessTokenAboutToExpireIsRenewed(t *testing.T) {
	e := newTokenEndpoint(t)
	e.expiresIn = 5 // within the library's margin, so it counts as expiring now
	f := newOAuthUpstream(t, e)
	s := newOAuthServer(t, e, f, &savedTokens{value: refreshValue})

	_, err := echo(t, s, "one")
	require.NoError(t, err)
	n := len(e.requests())
	_, err = echo(t, s, "two")
	require.NoError(t, err)
	assert.Greater(t, len(e.requests()), n, "renewed for the next request")
	assert.Contains(t, f.presented(), fmt.Sprintf("Bearer access-token-%d-c0de", len(e.requests())))
}

func TestAReplacedRefreshTokenIsKeptBeforeTheAccessTokenIsUsed(t *testing.T) {
	e := newTokenEndpoint(t)
	e.expiresIn = 5
	e.rotate = "refresh-token-2-9a9a"
	f := newOAuthUpstream(t, e)
	saved := &savedTokens{value: refreshValue}
	s := newOAuthServer(t, e, f, saved)

	_, err := echo(t, s, "one")
	require.NoError(t, err)
	assert.Equal(t, []string{"refresh-token-2-9a9a"}, saved.saves)
	_, err = echo(t, s, "two")
	require.NoError(t, err)
	reqs := e.requests()
	assert.Equal(t, "refresh-token-2-9a9a", reqs[len(reqs)-1].Get("refresh_token"), "the next renewal uses the new one")
	assert.Equal(t, []string{"refresh-token-2-9a9a"}, saved.saves, "written once")
}

func TestAReplacedRefreshTokenThatCannotBeKeptFailsTheCall(t *testing.T) {
	e := newTokenEndpoint(t)
	e.rotate = "refresh-token-2-9a9a"
	f := newOAuthUpstream(t, e)
	saved := &savedTokens{value: refreshValue, fail: errors.New("read-only file system")}
	s := newOAuthServer(t, e, f, saved)

	_, err := echo(t, s, "one")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "could not keep the refresh token")
	assert.NotContains(t, err.Error(), "refresh-token-2-9a9a")
	assert.NotContains(t, err.Error(), "access-token-1")
	assert.Equal(t, int32(0), f.calls.Load(), "the access token is never used")
}

func TestARefusedRefreshTokenFailsTheCallSayingToAuthorizeAgain(t *testing.T) {
	e := newTokenEndpoint(t)
	e.refuse = "invalid_grant"
	f := newOAuthUpstream(t, e)
	s := newOAuthServer(t, e, f, &savedTokens{value: refreshValue})

	_, err := echo(t, s, "one")
	require.Error(t, err)
	assert.Contains(t, err.Error(), `upstream "cal"`)
	assert.Contains(t, err.Error(), "invalid_grant")
	assert.Contains(t, err.Error(), "pao upstream authorize")
	assert.NotContains(t, err.Error(), refreshValue, "not even where the provider echoes it")
	assert.NotContains(t, err.Error(), clientSecretValue)
	assert.Equal(t, int32(0), f.calls.Load())
	assert.Len(t, e.requests(), 1, "asked once for the call, not in a loop")

	_, err = echo(t, s, "two")
	require.Error(t, err)
	assert.Len(t, e.requests(), 2, "the next call reads the secrets again and asks once more")
	e.mu.Lock()
	e.refuse = ""
	e.mu.Unlock()
	_, err = echo(t, s, "three")
	require.NoError(t, err, "a renewed authorization works from the next connection")
}

func TestAnEmptyRefreshTokenAsksForAuthorization(t *testing.T) {
	e := newTokenEndpoint(t)
	f := newOAuthUpstream(t, e)
	s := newOAuthServer(t, e, f, &savedTokens{value: "\n"})
	_, err := echo(t, s, "one")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "authorize it with pao upstream authorize")
	assert.Empty(t, e.requests())
}

func TestTheTokenEndpointsRedirectIsNotFollowed(t *testing.T) {
	away := newRecorder(t)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, away.url, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(ts.Close)
	e := newTokenEndpoint(t)
	f := newOAuthUpstream(t, e)
	s := New(oauthConf(f.url, ts.URL+"/token"), nil).WithOAuth((&savedTokens{value: refreshValue}).secrets())
	t.Cleanup(func() { _ = s.Close() })

	_, err := echo(t, s, "one")
	require.Error(t, err)
	assert.Equal(t, int32(0), away.hits.Load(), "the client secret and refresh token go to the configured endpoint alone")
}

func TestTheScrubCoversEveryValueOfTheCredential(t *testing.T) {
	e := newTokenEndpoint(t)
	e.rotate = "refresh-token-2-9a9a"
	f := newOAuthUpstream(t, e)
	s := newOAuthServer(t, e, f, &savedTokens{value: refreshValue})

	got, err := echo(t, s, "a "+clientSecretValue+" b "+refreshValue+" c access-token-1-c0de d refresh-token-2-9a9a e")
	require.NoError(t, err)
	assert.Equal(t, "a [credential removed] b [credential removed] c [credential removed] d [credential removed] e", got)
}

func TestAnExpiredAccessTokenIsNoLongerScrubbed(t *testing.T) {
	s := New(oauthConf("https://mcp.example", "https://oauth.example/token"), nil)
	s.remember("forever-value", time.Time{})
	s.remember("live-value", time.Now().Add(time.Hour))
	s.remember("expired-value", time.Now().Add(-time.Minute))
	assert.Equal(t, "[credential removed] expired-value [credential removed]", s.scrub("forever-value expired-value live-value"),
		"expired since it was kept")
	s.remember("another", time.Now().Add(time.Hour))
	s.vmu.RLock()
	_, kept := s.known["expired-value"]
	s.vmu.RUnlock()
	assert.False(t, kept, "and is let go of")
}

func TestTheOperatorAuthorizesOnceWithPKCEAndAState(t *testing.T) {
	e := newTokenEndpoint(t)
	e.rotate = "refresh-token-new-4d4d"
	o := *oauthConf("https://mcp.example", e.url).OAuth
	a, err := Authorize(o, clientSecretValue)
	require.NoError(t, err)

	link, err := url.Parse(a.URL)
	require.NoError(t, err)
	q := link.Query()
	assert.Equal(t, "accounts.example", link.Host)
	assert.Equal(t, "code", q.Get("response_type"))
	assert.Equal(t, "client-1", q.Get("client_id"))
	assert.Equal(t, "events", q.Get("scope"))
	assert.Equal(t, config.DefaultRedirectURL, q.Get("redirect_uri"))
	assert.Equal(t, "offline", q.Get("access_type"), "so the provider gives a refresh token")
	assert.Equal(t, "consent", q.Get("prompt"))
	assert.Equal(t, "S256", q.Get("code_challenge_method"))
	assert.NotEmpty(t, q.Get("state"))
	assert.NotContains(t, a.URL, clientSecretValue)

	_, err = a.Finish(context.Background(), config.DefaultRedirectURL+"?code=c1&state=other")
	assert.ErrorContains(t, err, "state does not match")
	_, err = a.Finish(context.Background(), config.DefaultRedirectURL+"?error=access_denied&state="+q.Get("state"))
	assert.ErrorContains(t, err, "access_denied")
	_, err = a.Finish(context.Background(), config.DefaultRedirectURL+"?state="+q.Get("state"))
	assert.ErrorContains(t, err, "holds no code")
	assert.Empty(t, e.requests(), "nothing is exchanged for a wrong answer")

	tok, err := a.Finish(context.Background(), config.DefaultRedirectURL+"?code=c1&state="+url.QueryEscape(q.Get("state")))
	require.NoError(t, err)
	assert.Equal(t, "refresh-token-new-4d4d", tok)
	reqs := e.requests()
	require.Len(t, reqs, 1)
	assert.Equal(t, "authorization_code", reqs[0].Get("grant_type"))
	assert.Equal(t, "c1", reqs[0].Get("code"))
	assert.Equal(t, clientSecretValue, reqs[0].Get("client_secret"))
	sum := sha256.Sum256([]byte(reqs[0].Get("code_verifier")))
	assert.Equal(t, q.Get("code_challenge"), base64.RawURLEncoding.EncodeToString(sum[:]), "the verifier answers the challenge")
}

func TestAnAuthorizationThatGivesNoRefreshTokenIsRefused(t *testing.T) {
	e := newTokenEndpoint(t)
	a, err := Authorize(*oauthConf("https://mcp.example", e.url).OAuth, clientSecretValue)
	require.NoError(t, err)
	state := a.state
	_, err = a.Finish(context.Background(), config.DefaultRedirectURL+"?code=c1&state="+url.QueryEscape(state))
	assert.ErrorContains(t, err, "gave no refresh token")
}

func TestASecretFileIsReplacedWholeAndKeptFromOthers(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "refresh")
	require.NoError(t, os.WriteFile(path, []byte("old"), 0o644))
	require.NoError(t, SaveSecretFile(path, "new-token"))
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "new-token\n", string(b))
	fi, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), fi.Mode().Perm())
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "no temporary file is left behind")
}

func TestARefreshTokenReplacedAtEveryRenewalDoesNotGrowTheScrub(t *testing.T) {
	e := newTokenEndpoint(t)
	e.expiresIn = 5
	f := newOAuthUpstream(t, e)
	saved := &savedTokens{value: refreshValue}
	s := newOAuthServer(t, e, f, saved)

	for i := range 5 {
		e.mu.Lock()
		e.rotate = fmt.Sprintf("refresh-token-r%d-77", i)
		e.mu.Unlock()
		_, err := echo(t, s, "x")
		require.NoError(t, err)
	}
	s.vmu.RLock()
	forever := 0
	for v, until := range s.known {
		if until.IsZero() {
			forever++
			assert.Contains(t, []string{clientSecretValue, saved.value}, v, "only the client secret and the refresh token in use are kept for good")
		}
	}
	s.vmu.RUnlock()
	assert.Equal(t, 2, forever)
	got, err := echo(t, s, "refresh-token-r3-77")
	require.NoError(t, err)
	assert.Equal(t, "[credential removed]", got, "a replaced one is still scrubbed for a while")
}
