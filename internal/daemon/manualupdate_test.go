package daemon

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/adminapi"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/update"
)

func TestManualUpdateThroughOperatorAPI(t *testing.T) {
	for _, auto := range []bool{false, true} {
		t.Run(map[bool]string{true: "scheduled", false: "manual"}[auto], func(t *testing.T) {
			opts := Options{Version: "pao-v0.36.0", Self: "/opt/pao", ConfigPath: "/etc/pao.yaml"}
			cfg := config.SelfUpdate{Auto: auto, Pin: opts.Version}
			var ready string
			u := newNodeUpdates(cfg, t.TempDir(), opts, nil, func(s *update.Staged) { ready = s.Tag })
			close(u.started)
			latest := "pao-v0.37.0"
			checks, stages := 0, 0
			u.auto.Latest = func(context.Context) (string, error) { checks++; return latest, nil }
			u.auto.Stage = func(ctx context.Context, tag, binary string, check update.Vet, report update.Report) (*update.Staged, error) {
				stages++
				assert.Equal(t, opts.Self, binary)
				assert.NotNil(t, check)
				assert.Equal(t, opts.Version, report.From)
				assert.Equal(t, latest, tag)
				if auto {
					_, err := u.scheduled(ctx).Once(ctx)
					require.ErrorContains(t, err, "already in progress")
				}
				if stages == 1 {
					return nil, errors.New("download interrupted")
				}
				return &update.Staged{Tag: tag}, nil
			}
			server, err := adminapi.New(nil, "test", adminapi.WithNodeUpdates(u))
			require.NoError(t, err)
			handler := server.Handler()
			call := func(method, path, body string, auth bool, want int) string {
				t.Helper()
				r := httptest.NewRequest(method, "/v1/node/update"+path, strings.NewReader(body))
				if auth {
					r.Header.Set("Authorization", "Bearer test")
				}
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, r)
				require.Equal(t, want, w.Code, w.Body.String())
				return w.Body.String()
			}
			const request = `{"tag":"pao-v0.37.0"}`
			call("POST", "/install", request, false, 401)
			call("POST", "/check", "", false, 401)
			call("POST", "/install", "{}", true, 400)
			assert.Contains(t, call("GET", "", "", true, 200), opts.Version)
			assert.Zero(t, checks)
			status := call("POST", "/check", "", true, 200)
			assert.Contains(t, status, latest)
			assert.Contains(t, status, `"newer":true`)
			assert.Zero(t, stages)
			latest = "pao-v0.38.0"
			assert.Contains(t, call("POST", "/install", request, true, 409), "changed")
			assert.Zero(t, stages)
			latest = "pao-v0.37.0"
			assert.Contains(t, call("POST", "/install", request, true, 409), "interrupted")
			assert.Empty(t, ready)
			call("POST", "/install", request, true, 202)
			assert.Equal(t, latest, ready)
			call("POST", "/install", request, true, 409)
			assert.Equal(t, 2, stages)
			assert.Equal(t, cfg.Pin, u.auto.Pin)
		})
	}
}

func TestManualUpdateHoldsOnOlderReleasesAndUnsupportedBuilds(t *testing.T) {
	for _, opts := range []Options{{Version: "deadbeef"}, {Version: "pao-v0.36.0", LegacySupervisor: true}, {Version: "pao-v0.38.0"}, {Version: "pao-v0.37.0"}} {
		opts.Self, opts.ConfigPath = "/opt/pao", "/etc/pao.yaml"
		u := newNodeUpdates(config.SelfUpdate{}, t.TempDir(), opts, nil, nil)
		close(u.started)
		u.auto.Latest = func(context.Context) (string, error) { return "pao-v0.37.0", nil }
		status, err := u.Check(t.Context())
		require.NoError(t, err)
		assert.NotContains(t, status.Version, "deadbeef")
		assert.Equal(t, "pao-v0.37.0", status.Latest)
		assert.True(t, !status.Newer || status.Unavailable != "")
		require.Error(t, u.Install(t.Context(), status.Latest))
	}
}
