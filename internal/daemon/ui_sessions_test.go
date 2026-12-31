package daemon

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/webauth"
	"github.com/yaad-index/personal-agent-orchestrator/internal/webui"
)

func TestOperatorSessionCookie(t *testing.T) {
	var cfg config.Orchestrator
	require.NoError(t, yaml.Unmarshal([]byte("ui:\n  operator_session_ttl: 45m\n  secure_cookie: true\n"), &cfg))
	h := webui.Handler(operatorSessions(&config.Config{Orchestrator: cfg}), "secret")
	r := httptest.NewRequest("POST", "/ui/api/login", strings.NewReader(`{"token":"secret"}`))
	r.Header.Set(webauth.Header, "1")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	cookies := w.Result().Cookies()
	require.Len(t, cookies, 1)
	require.Equal(t, 2700, cookies[0].MaxAge)
	require.True(t, cookies[0].Secure)
}
