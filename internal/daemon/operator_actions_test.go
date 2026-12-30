package daemon

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/nodeadmin"
)

type operationGate struct {
	req   gate.Request
	allow bool
}

func (g *operationGate) Decide(_ context.Context, r gate.Request) gate.Decision {
	g.req = r
	return gate.Decision{Allow: g.allow, Via: "operator"}
}

func TestOperatorActions(t *testing.T) {
	for name, op := range operations {
		t.Run(name, func(t *testing.T) {
			var logs bytes.Buffer
			g := &operationGate{}
			tier := config.NodeAdmin
			s := &nodeadmin.Service{Gate: g, Log: slog.New(slog.NewTextHandler(&logs, nil)), Carries: func(string) []string { return []string{"ops"} }, TierOf: func([]string) config.NodeTier { return tier }}
			calls := 0
			installOperations(s, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				require.Equal(t, op.method, r.Method)
				require.Equal(t, "Bearer local", r.Header.Get("Authorization"))
				w.WriteHeader(204)
			}), "local", "", nil)
			in := nodeadmin.OperatorInput{Operation: name, Name: "test"}
			run := func() error { _, err := s.Operator(t.Context(), access.Agent("helper"), in); return err }
			if op.tier == config.NodeRoot {
				require.ErrorIs(t, run(), nodeadmin.ErrForbidden)
				tier = config.NodeRoot
			}
			require.ErrorIs(t, run(), nodeadmin.ErrDenied)
			require.Equal(t, nodeadmin.Action(op.tier, "operate_"+name), g.req.Tool)
			require.Equal(t, "helper", g.req.Agent)
			require.Contains(t, logs.String(), "refused")
			require.Zero(t, calls)
			if op.path == "-" {
				return
			}
			g.allow = true
			require.NoError(t, run())
			require.Equal(t, 1, calls)
			require.Contains(t, logs.String(), "helper")
		})
	}
}
