package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/adminapi"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/nodeadmin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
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
			s := &nodeadmin.Service{Gate: g, Log: slog.New(slog.NewTextHandler(&logs, nil)), Carries: func(name string) []string {
				if name == "helper" {
					return []string{"ops"}
				}
				return []string{"basic"}
			}, TierOf: func(tags []string) config.NodeTier {
				if tags[0] == "ops" {
					return tier
				}
				return config.NodeNone
			}}
			calls := 0
			installOperations(s, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				require.Equal(t, op.method, r.Method)
				require.Equal(t, "Bearer local", r.Header.Get("Authorization"))
				w.WriteHeader(204)
			}), "local", "", operatorEnvironment{})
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
			if op.path == "-" || name == "spawn" {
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
	adminapi.IdentityAPI
	name, level string
}

func (c *chatLevelRecorder) SetChatLevel(_ context.Context, name, level string) error {
	c.name, c.level = name, level
	return nil
}

func TestOperatorLocalDispatch(t *testing.T) {
	levels := &chatLevelRecorder{}
	srv, err := adminapi.New(nil, "private", adminapi.WithIdentity(levels), adminapi.WithNode(func() apitypes.NodeJSON { return apitypes.NodeJSON{Build: "v1"} }))
	require.NoError(t, err)
	var logs bytes.Buffer
	g := &operationGate{allow: true}
	s := &nodeadmin.Service{Gate: g, Log: slog.New(slog.NewTextHandler(&logs, nil)), Carries: func(name string) []string {
		if name == "helper" {
			return []string{"ops"}
		}
		return []string{"basic"}
	}, TierOf: func(tags []string) config.NodeTier {
		if len(tags) > 0 && tags[0] == "ops" {
			return config.NodeAdmin
		}
		return config.NodeNone
	}}
	installOperations(s, srv.Handler(), "private", "", operatorEnvironment{})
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

func TestOperatorTargetTierAndLiveAnswers(t *testing.T) {
	tier := config.NodeAdmin
	s := &nodeadmin.Service{Gate: triggerAdminGate{via: "operator"}, Carries: func(name string) []string { return []string{name} }, TierOf: func(tags []string) config.NodeTier {
		for _, tag := range tags {
			if tag == "protected" {
				return config.NodeRoot
			}
			if tag == "helper" {
				return tier
			}
		}
		return config.NodeNone
	}}
	calls := 0
	installOperations(s, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { calls++; w.WriteHeader(204) }), "private", "", operatorEnvironment{target: func(_ context.Context, id string) (task.Task, error) { return task.Task{Tags: []string{id}}, nil }})
	run := func(in nodeadmin.OperatorInput) error {
		_, err := s.Operator(t.Context(), access.Agent("helper"), in)
		return err
	}
	for _, op := range []string{"spawn", "create_task", "edit_task", "start", "resume", "restart", "accept_task", "promote_task", "release_task", "retry_task", "resume_task"} {
		in := nodeadmin.OperatorInput{Operation: op, Name: "protected"}
		if op == "spawn" || op == "create_task" || op == "edit_task" {
			in.Name = "ordinary"
			in.Body = map[string]any{"tags": []string{"protected"}}
		}
		before := calls
		tier = config.NodeAdmin
		require.ErrorIs(t, run(in), nodeadmin.ErrForbidden, op)
		require.Equal(t, before, calls)
		tier = config.NodeRoot
		require.NoError(t, run(in), op)
		require.Equal(t, before+1, calls)
	}
	tier = config.NodeAdmin
	require.ErrorIs(t, run(nodeadmin.OperatorInput{Operation: "spawn", Body: map[string]any{"profile": "protected"}}), nodeadmin.ErrForbidden)
	tier = config.NodeRoot
	s.Gate = triggerAdminGate{via: "rule"}
	before := calls
	for _, op := range []string{"accept_task", "decide", "choose"} {
		require.ErrorIs(t, run(nodeadmin.OperatorInput{Operation: op, Name: "ordinary"}), nodeadmin.ErrDenied)
	}
	require.Equal(t, before, calls)
}

func TestOperatorConfigRefusals(t *testing.T) {
	origin, clone, syncer, _ := syncNode(t)
	srv, err := adminapi.New(nil, "private", adminapi.WithConfigSync(syncer))
	require.NoError(t, err)
	var logs bytes.Buffer
	var notice string
	s := &nodeadmin.Service{
		Gate:    &operationGate{allow: true},
		Log:     slog.New(slog.NewTextHandler(&logs, nil)),
		Carries: func(string) []string { return []string{"ops"} },
		TierOf:  func([]string) config.NodeTier { return config.NodeRoot },
		Warn:    func(_ context.Context, _, text string) { notice = text },
	}
	installOperations(s, srv.Handler(), "private", filepath.Join(clone, "pao.yaml"), operatorEnvironment{})
	refused := func(in nodeadmin.OperatorInput, reasons ...string) {
		t.Helper()
		logs.Reset()
		notice = ""
		_, err := s.Operator(t.Context(), access.Agent("helper"), in)
		for _, reason := range reasons {
			require.ErrorContains(t, err, reason)
		}
		require.Contains(t, notice, err.Error())
		require.Contains(t, logs.String(), "err="+strconv.Quote(err.Error()))
	}

	sync := nodeadmin.OperatorInput{Operation: "config_sync"}
	tip := commitConfig(t, origin, "bogus: true\n")
	refused(sync, "field bogus not found")
	refused(nodeadmin.OperatorInput{Operation: "config_rollback", Name: tip}, "field bogus not found")

	// Point the next tip at a missing local repository.
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	t.Setenv("LC_ALL", "C")
	modules := "[submodule \"skills\"]\n path = skills\n url = ./missing.git\n"
	require.NoError(t, os.WriteFile(filepath.Join(origin, ".gitmodules"), []byte(modules), 0o600))
	gitIn(t, origin, "restore", "--source=HEAD^", "--staged", "--worktree", "pao.yaml")
	gitIn(t, origin, "add", ".gitmodules")
	gitIn(t, origin, "update-index", "--add", "--cacheinfo", "160000", tip, "skills")
	gitIn(t, origin, "commit", "-m", "add unavailable submodule")
	refused(sync, "git submodule update", "missing.git", "does not exist")
}

type grantRecorder struct {
	added, removed []apitypes.GrantJSON
}

func (g *grantRecorder) Grants(context.Context, string) (apitypes.GrantsJSON, error) {
	return apitypes.GrantsJSON{}, nil
}

func (g *grantRecorder) AddGrant(_ context.Context, x apitypes.GrantJSON) (apitypes.GrantChangeJSON, error) {
	g.added = append(g.added, x)
	return apitypes.GrantChangeJSON{Changed: true}, nil
}

func (g *grantRecorder) RemoveGrant(_ context.Context, x apitypes.GrantJSON) (apitypes.GrantChangeJSON, error) {
	g.removed = append(g.removed, x)
	return apitypes.GrantChangeJSON{Changed: true}, nil
}

func TestARootAgentGrantsRevokesAndRemembersThroughTheGate(t *testing.T) {
	grants := &grantRecorder{}
	policy, err := gate.LoadPolicy(filepath.Join(t.TempDir(), "policy.json"))
	require.NoError(t, err)
	srv, err := adminapi.New(nil, "private", adminapi.WithGrants(grants), adminapi.WithRemembered(policy))
	require.NoError(t, err)
	g := &operationGate{allow: true}
	tier := config.NodeAdmin
	s := &nodeadmin.Service{Gate: g, Carries: func(string) []string { return []string{"ops"} },
		TierOf: func([]string) config.NodeTier { return tier }}
	installOperations(s, srv.Handler(), "private", "", operatorEnvironment{})
	run := func(in nodeadmin.OperatorInput) error {
		_, err := s.Operator(t.Context(), access.Agent("helper"), in)
		return err
	}
	grant := nodeadmin.OperatorInput{Operation: "grant", Body: map[string]any{"subject": "agent:worker", "kind": "tool", "tag": "home"}}
	revoke := nodeadmin.OperatorInput{Operation: "revoke_grant", Query: map[string]string{"subject": "agent:worker", "kind": "tool", "tag": "home"}}
	remember := nodeadmin.OperatorInput{Operation: "remember", Body: map[string]any{"tool": "pao.books__search", "input": map[string]any{"q": "x"}}}
	for _, in := range []nodeadmin.OperatorInput{grant, revoke, remember} {
		require.ErrorIs(t, run(in), nodeadmin.ErrForbidden, "%s needs node-root", in.Operation)
	}
	require.Empty(t, grants.added)
	require.Empty(t, policy.Remembered())

	tier = config.NodeRoot
	require.NoError(t, run(grant))
	require.Equal(t, "pao.node_root.operate_grant", g.req.Tool)
	require.Contains(t, string(g.req.Input), "agent:worker", "the gate is shown the grant")
	require.Equal(t, []apitypes.GrantJSON{{Subject: "agent:worker", Kind: "tool", Tag: "home"}}, grants.added)
	require.NoError(t, run(revoke))
	require.Equal(t, "pao.node_root.operate_revoke_grant", g.req.Tool)
	require.Equal(t, grants.added, grants.removed)
	require.NoError(t, run(remember))
	require.Equal(t, "pao.node_root.operate_remember", g.req.Tool)
	rule, ok := policy.Lookup("pao.books__search", `{"q":"x"}`)
	require.True(t, ok)
	require.Equal(t, gate.EffectAllow, rule.Effect)

	g.allow = false
	require.ErrorIs(t, run(nodeadmin.OperatorInput{Operation: "remember", Body: map[string]any{"tool": "other", "input": map[string]any{}}}), nodeadmin.ErrDenied)
	require.Len(t, policy.Remembered(), 1, "a refused act remembers nothing")
}
