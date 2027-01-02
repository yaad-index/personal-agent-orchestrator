package daemon

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

func TestUserSessionCookieFromConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pao.yaml")
	for _, proxied := range []bool{false, true} {
		raw := "node: n\nprofiles_dir: p\nstate_dir: s\ntoken_env: T\nui:\n  user_listen: 127.0.0.1:7745\n"
		if proxied {
			raw += "  user_trusted_proxies: [127.0.0.1]\n"
		}
		require.NoError(t, os.WriteFile(path, []byte(raw), 0600))
		cfg, err := config.Load(path)
		require.NoError(t, err)
		w := httptest.NewRecorder()
		require.NoError(t, newUserSessions(cfg.Orchestrator.UI).SignIn(w, httptest.NewRequest("POST", "/", nil), "user"))
		cookies := w.Result().Cookies()
		require.Len(t, cookies, 1)
		require.Equal(t, proxied, cookies[0].Secure)
	}
}
