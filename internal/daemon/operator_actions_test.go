package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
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

type chatLevelRecorder struct {
	local.IdentityAPI
	name, level string
}

func (c *chatLevelRecorder) SetChatLevel(_ context.Context, name, level string) error {
	c.name, c.level = name, level
	return nil
}

func TestOperatorLocalDispatch(t *testing.T) {
	levels := &chatLevelRecorder{}
	srv, err := local.New(nil, "private", local.WithIdentity(levels), local.WithNode(func() local.NodeJSON { return local.NodeJSON{Build: "v1"} }))
	require.NoError(t, err)
	var logs bytes.Buffer
	g := &operationGate{allow: true}
	s := &nodeadmin.Service{Gate: g, Log: slog.New(slog.NewTextHandler(&logs, nil)), Carries: func(string) []string { return []string{"ops"} }, TierOf: func(tags []string) config.NodeTier {
		if len(tags) > 0 && tags[0] == "ops" {
			return config.NodeAdmin
		}
		return config.NodeNone
	}}
	installOperations(s, srv.Handler(), "private", "", nil)
	run := func(in nodeadmin.OperatorInput) (any, error) {
		return s.Operator(t.Context(), access.Agent("helper"), in)
	}
	v, err := run(nodeadmin.OperatorInput{Operation: "node"})
	require.NoError(t, err)
	require.Contains(t, string(v.(json.RawMessage)), `"build":"v1"`)
	_, err = run(nodeadmin.OperatorInput{Operation: "chat_level", Name: "person", Body: map[string]any{"level": "warn"}})
	require.NoError(t, err)
	require.Equal(t, "person", levels.name)
	require.Equal(t, "warn", levels.level)
	require.Contains(t, logs.String(), "node act done")
	_, err = run(nodeadmin.OperatorInput{Operation: "spawn", Body: map[string]any{"tags": []string{"ops"}}})
	require.ErrorIs(t, err, nodeadmin.ErrForbidden)
	for _, in := range []nodeadmin.OperatorInput{{Operation: "chat_level", Name: "../operator"}, {Operation: "rotate_key"}, {Operation: "profile", Name: "missing"}} {
		_, err = run(in)
		require.Error(t, err)
	}
	require.Contains(t, logs.String(), "node act failed")
	require.NotContains(t, logs.String(), "private")
}
