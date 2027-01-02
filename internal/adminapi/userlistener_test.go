package adminapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/userapi"
	"github.com/yaad-index/personal-agent-orchestrator/internal/webui"
)

type everyone struct{}

func (everyone) Since(string) (time.Time, bool) { return time.Time{}, true }

type noChat struct{}

func (noChat) SendPrivate(context.Context, string, string) error { return nil }

// No admin route is served on the user listener (ADR-0162): every route of
// the admin API, and every handler mounted beside it, is not found there,
// even for a signed-in person calling from the user UI's page. The user
// surface's features are left unset, so a call that reached one would panic.
func TestNoAdminRouteIsReachableOnTheUserListener(t *testing.T) {
	sessions := userapi.NewSessions(time.Hour, false)
	h := userapi.New(userapi.Config{CodeTTL: time.Minute}, userapi.Features{}, everyone{}, noChat{}, sessions, webui.MeHandler()).Handler()
	w := httptest.NewRecorder()
	require.NoError(t, sessions.SignIn(w, httptest.NewRequest("POST", "/", nil), "alice"))
	cookie := w.Result().Cookies()[0]

	routes := append([]struct{ method, path string }{
		// what the admin listener mounts beside its API
		{"GET", webui.Prefix},
		{"GET", webui.Prefix + "api/session"},
		{"POST", webui.Prefix + "api/login"},
		{"GET", "/mcp"},
		{"POST", "/mcp"},
		{"GET", "/docs/"},
	}, operatorRoutes...)
	for _, route := range routes {
		for _, auth := range []string{"", "Bearer " + token} {
			r := httptest.NewRequest(route.method, route.path, nil)
			r.AddCookie(cookie)
			r.Header.Set("X-Pao-UI", "1")
			if auth != "" {
				r.Header.Set("Authorization", auth)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			require.Equal(t, http.StatusNotFound, w.Code, "%s %s auth=%q", route.method, route.path, auth != "")
		}
	}
}
