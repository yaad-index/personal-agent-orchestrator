package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/webauth"
)

const token = "operator-token"

func init() { failDelay = 0 }

func do(t *testing.T, h http.Handler, method, path, body string, header map[string]string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	for k, v := range header {
		r.Header.Set(k, v)
	}
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

var ui = map[string]string{webauth.Header: "1"}

func signIn(t *testing.T, h http.Handler) *http.Cookie {
	t.Helper()
	w := do(t, h, "POST", "/ui/api/login", `{"token":"`+token+`"}`, ui)
	require.Equal(t, http.StatusNoContent, w.Code)
	cs := w.Result().Cookies()
	require.Len(t, cs, 1)
	return cs[0]
}

func TestThePageIsServedWithAPolicyThatAllowsOnlyPao(t *testing.T) {
	h := Handler(NewSessions(12*time.Hour, false), token)
	w := do(t, h, "GET", "/ui/", "", nil)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `<div id="app">`)
	csp := w.Header().Get("Content-Security-Policy")
	for _, d := range []string{"default-src 'none'", "script-src 'self'", "style-src 'self'", "connect-src 'self'", "frame-ancestors 'none'", "base-uri 'none'"} {
		assert.Contains(t, csp, d)
	}
	assert.NotContains(t, csp, "unsafe")
	assert.Equal(t, "DENY", w.Header().Get("X-Frame-Options"))
	assert.Equal(t, "nosniff", w.Header().Get("X-Content-Type-Options"))
	assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	assert.NotContains(t, w.Body.String(), "<script>", "no inline script for the policy to block")

	w = do(t, h, "GET", "/ui", "", nil)
	assert.Equal(t, http.StatusFound, w.Code)
	assert.Equal(t, "/ui/", w.Header().Get("Location"))
}

func TestTheBuiltFilesAreServedAndCachedForGood(t *testing.T) {
	h := Handler(NewSessions(12*time.Hour, false), token)
	page := do(t, h, "GET", "/ui/", "", nil).Body.String()
	i := strings.Index(page, "/ui/assets/")
	require.GreaterOrEqual(t, i, 0, "the page names its script")
	asset := page[i:]
	asset = asset[:strings.IndexAny(asset, `"'`)]
	w := do(t, h, "GET", asset, "", nil)
	require.Equal(t, http.StatusOK, w.Code, asset)
	assert.Contains(t, w.Header().Get("Cache-Control"), "immutable")
	assert.NotEmpty(t, w.Header().Get("Content-Security-Policy"))
	assert.Equal(t, http.StatusNotFound, do(t, h, "GET", "/ui/assets/nope.js", "", nil).Code)
}

func TestSigningInNeedsTheTokenAndTheUIsOwnHeader(t *testing.T) {
	s := NewSessions(12*time.Hour, false)
	h := Handler(s, token)
	assert.Equal(t, http.StatusForbidden, do(t, h, "POST", "/ui/api/login", `{"token":"`+token+`"}`, nil).Code, "not from the UI's page")
	w := do(t, h, "POST", "/ui/api/login", `{"token":"wrong"}`, ui)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
	assert.Empty(t, w.Result().Cookies())
	assert.Equal(t, http.StatusBadRequest, do(t, h, "POST", "/ui/api/login", `not json`, ui).Code)

	c := signIn(t, h)
	assert.Equal(t, CookieName, c.Name)
	assert.True(t, c.HttpOnly, "no script can read it")
	assert.Equal(t, http.SameSiteStrictMode, c.SameSite, "no other site's request carries it")
	assert.Equal(t, "/", c.Path)
	assert.Len(t, c.Value, 64)
	assert.Equal(t, int((12*time.Hour)/time.Second), c.MaxAge)
	require.Len(t, s.List(), 1)
	assert.Equal(t, "operator", s.List()[0].Subject)

	assert.Equal(t, http.StatusNoContent, do(t, h, "GET", "/ui/api/session", "", nil, c).Code)
	assert.Equal(t, http.StatusUnauthorized, do(t, h, "GET", "/ui/api/session", "", nil).Code)
	assert.Equal(t, http.StatusUnauthorized, do(t, h, "GET", "/ui/api/session", "", nil, &http.Cookie{Name: CookieName, Value: strings.Repeat("0", 64)}).Code)
}

func TestSigningOutEndsTheSession(t *testing.T) {
	s := NewSessions(12*time.Hour, false)
	h := Handler(s, token)
	c := signIn(t, h)
	assert.Equal(t, http.StatusForbidden, do(t, h, "POST", "/ui/api/logout", "", nil, c).Code, "a page elsewhere cannot sign you out")
	w := do(t, h, "POST", "/ui/api/logout", "", ui, c)
	require.Equal(t, http.StatusNoContent, w.Code)
	require.Len(t, w.Result().Cookies(), 1)
	assert.Negative(t, w.Result().Cookies()[0].MaxAge, "the cookie is cleared")
	assert.Equal(t, http.StatusUnauthorized, do(t, h, "GET", "/ui/api/session", "", nil, c).Code, "and the session is gone on the node")
}

func TestOnlyTheUIsOwnPageMayChangeSomething(t *testing.T) {
	r := func(header map[string]string) *http.Request {
		req := httptest.NewRequest("POST", "http://127.0.0.1:7744/v1/messages", nil)
		for k, v := range header {
			req.Header.Set(k, v)
		}
		return req
	}
	assert.True(t, webauth.FromUI(r(map[string]string{webauth.Header: "1"})))
	assert.True(t, webauth.FromUI(r(map[string]string{webauth.Header: "1", "Origin": "http://127.0.0.1:7744"})))
	assert.False(t, webauth.FromUI(r(nil)), "no header")
	assert.False(t, webauth.FromUI(r(map[string]string{webauth.Header: "yes"})))
	assert.False(t, webauth.FromUI(r(map[string]string{webauth.Header: "1", "Origin": "http://evil.example"})), "another site's page")
	assert.False(t, webauth.FromUI(r(map[string]string{webauth.Header: "1", "Origin": "http://127.0.0.1:7745"})), "another port is another origin")
}

func TestNoTokenMeansNoSignIn(t *testing.T) {
	h := Handler(NewSessions(12*time.Hour, false), "")
	assert.Equal(t, http.StatusUnauthorized, do(t, h, "POST", "/ui/api/login", `{"token":""}`, ui).Code)
}

func TestManageOperatorSessions(t *testing.T) {
	s := NewSessions(time.Hour, false)
	h := Handler(s, token)
	a, b := signIn(t, h), signIn(t, h)
	const path = "/ui/api/sessions"
	require.Equal(t, 401, do(t, h, "GET", path, "", ui).Code)
	require.Equal(t, 403, do(t, h, "DELETE", path, "", nil, a).Code)
	w := do(t, h, "GET", path, "", ui, a)
	require.Equal(t, 200, w.Code)
	r := httptest.NewRequest("GET", path, nil)
	r.AddCookie(b)
	session, ok := s.Lookup(r)
	require.True(t, ok)
	var rows []map[string]string
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &rows))
	require.Len(t, rows, 2)
	for i, v := range s.List() {
		require.Equal(t, map[string]string{"id": v.ID, "subject": "operator", "started": v.Started.Format(time.RFC3339Nano), "expires": v.Expires.Format(time.RFC3339Nano)}, rows[i])
	}
	require.NotContains(t, w.Body.String(), b.Value)
	require.Equal(t, 204, do(t, h, "DELETE", path+"/"+session.ID, "", ui, a).Code)
	require.False(t, s.Authorized(r))
	require.Equal(t, 404, do(t, h, "DELETE", path+"/"+session.ID, "", ui, a).Code)
	other := httptest.NewRequest("GET", path, nil)
	other.AddCookie(signIn(t, h))
	require.True(t, s.Authorized(other))
	require.Equal(t, 204, do(t, h, "DELETE", path, "", ui, a).Code)
	require.False(t, s.Authorized(other))
	require.Empty(t, s.List())
}
