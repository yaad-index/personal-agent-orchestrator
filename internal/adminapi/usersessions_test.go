package adminapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/webauth"
)

// The admin lists people's sign-ins to the user UI and ends them, one or all
// of a person's (ADR-0162).
func TestTheAdminEndsPeoplesUserUISessions(t *testing.T) {
	people := webauth.NewSessions(webauth.Config{CookieName: "pao_me", TTL: time.Hour})
	signIn := func(name string) {
		require.NoError(t, people.SignIn(httptest.NewRecorder(), httptest.NewRequest("POST", "/", nil), name))
	}
	signIn("alice")
	signIn("alice")
	signIn("bob")
	_, ts := newServer(t, &fakeLayer{}, WithUserSessions(people))

	list := func() []webauth.Session {
		resp := do(t, ts, "GET", "/v1/identity/sessions", "", bearer())
		require.Equal(t, http.StatusOK, resp.StatusCode)
		var out []webauth.Session
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&out))
		return out
	}
	all := list()
	require.Len(t, all, 3)

	var bobs string
	for _, s := range all {
		if s.Subject == "bob" {
			bobs = s.ID
		}
	}
	assert.Equal(t, http.StatusNoContent, do(t, ts, "DELETE", "/v1/identity/sessions/"+bobs, "", bearer()).StatusCode)
	assert.Equal(t, http.StatusNotFound, do(t, ts, "DELETE", "/v1/identity/sessions/"+bobs, "", bearer()).StatusCode)
	require.Len(t, list(), 2)

	assert.Equal(t, http.StatusNoContent, do(t, ts, "DELETE", "/v1/identity/subjects/alice/sessions", "", bearer()).StatusCode)
	assert.Empty(t, list())

	// Only the admin: a person's session is no credential here.
	assert.Equal(t, http.StatusUnauthorized, do(t, ts, "GET", "/v1/identity/sessions", "", "").StatusCode)
}
