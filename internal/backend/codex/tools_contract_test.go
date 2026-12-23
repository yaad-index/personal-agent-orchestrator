//go:build contract

package codex_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/agenttoken"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend/codex"
	"github.com/yaad-index/personal-agent-orchestrator/internal/budget"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mcpsrv"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/upstream"
)

type probeProxy struct {
	t     *testing.T
	calls atomic.Int32
	query string
}

func (p *probeProxy) Tools(context.Context) []upstream.Tool {
	schema := map[string]any{"type": "object", "properties": map[string]any{"q": map[string]any{"type": "string"}}}
	return []upstream.Tool{
		{Name: "search__query", Tags: []string{"research"}, Description: "Search", InputSchema: schema},
		{Name: "search__private", Tags: []string{"private"}, Description: "Search", InputSchema: schema},
	}
}

func (p *probeProxy) Call(ctx context.Context, name string, args json.RawMessage) (*mcp.CallToolResult, error) {
	p.calls.Add(1)
	var in struct{ Q string }
	if upstream.AgentOf(ctx) != "probe" || name != "search__query" || json.Unmarshal(args, &in) != nil || in.Q != p.query {
		p.t.Error("unexpected upstream call")
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "granted-" + p.query}}}, nil
}

type sessionResponse struct {
	http.ResponseWriter
	status int
}

func (s *sessionResponse) WriteHeader(status int) {
	s.status = status
	s.ResponseWriter.WriteHeader(status)
}

func (s *sessionResponse) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func TestConfiguredTools(t *testing.T) {
	for _, bin := range []string{"codex", "tmux", "zstd"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip(bin + " missing")
		}
	}
	for _, mode := range []string{"tools", "tools-api"} {
		t.Run(mode, func(t *testing.T) {
			proxy := &probeProxy{t: t, query: "allowed-first"}
			var revoked atomic.Bool
			auth := access.Matrix{Carries: func(agent string) []string {
				if agent == "probe" && !revoked.Load() {
					return []string{"research"}
				}
				return nil
			}}
			rules := []gate.Rule{
				{Tool: "mcp__pao__search__query", Match: "hook-block", Effect: gate.EffectDeny},
				{Tool: "pao.search__query", Match: "service-block", Effect: gate.EffectDeny},
				{Tool: "pao.search__query", Match: "allowed|revoked", Effect: gate.EffectAllow},
			}
			rules = append(rules, mcpsrv.GateRules(mcpsrv.DefaultServerName, proxy.Tools(t.Context())...)...)
			policy, err := gate.LoadPolicy(filepath.Join(t.TempDir(), "policy"), rules...)
			require.NoError(t, err)
			// The listener stays up. Replace all MCP session state and
			// restore only the per-agent token, as on daemon adoption.
			var restarted, answered atomic.Bool
			newServer := func(up *probeProxy, ack func(string)) *mcpsrv.Server {
				tokens := agenttoken.New()
				tokens.Restore("probe", "fixture-agent")
				resolver := mcpsrv.AgentResolver{Tokens: tokens, Alive: func(name string) bool { return name == "probe" }}
				return mcpsrv.New(nil, resolver, mcpsrv.WithProxy(up), mcpsrv.WithAuthorizer(auth), mcpsrv.WithGate(&gate.Gate{Policy: policy}), mcpsrv.WithAnswered(ack))
			}
			first := newServer(proxy, nil)
			next := &probeProxy{t: t, query: "allowed-second"}
			second := newServer(next, func(agent string) {
				if agent == "probe" {
					answered.Store(true)
				}
			})
			before, after := first.Handler(), second.Handler()
			var old atomic.Pointer[string]
			var stale, fresh atomic.Bool
			endpoint := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				id := r.Header.Get("Mcp-Session-Id")
				if !restarted.Load() {
					if id != "" {
						old.CompareAndSwap(nil, &id)
					}
					before.ServeHTTP(w, r)
					return
				}
				prior := old.Load()
				if prior == nil || id == "" || id != *prior {
					if id != "" && prior != nil {
						fresh.Store(true)
					}
					after.ServeHTTP(w, r)
					return
				}
				res := &sessionResponse{ResponseWriter: w}
				after.ServeHTTP(res, r)
				if res.status == http.StatusNotFound {
					stale.Store(true)
				} else {
					t.Errorf("stale session got %d", res.status)
				}
			})
			restart := func() {
				restarted.Store(true)
				first.Forget(access.Agent("probe"))
			}
			codex.RunConfiguredCLI(t, mode, &codex.ToolTrial{Handler: endpoint, Policy: policy, Restart: restart, Revoke: func() { revoked.Store(true) }})
			require.True(t, answered.Load())
			require.True(t, fresh.Load(), "no new session")
			require.True(t, stale.Load(), "old session was never refused")
			require.Equal(t, int32(1), proxy.calls.Load())
			require.Equal(t, int32(1), next.calls.Load())
		})
	}
}

func TestConfiguredSchedule(t *testing.T) {
	for _, bin := range []string{"codex", "tmux", "zstd"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip(bin + " missing")
		}
	}
	for _, mode := range []string{"schedule", "schedule-service", "schedule-api"} {
		t.Run(mode, func(t *testing.T) {
			rules := []gate.Rule{
				{Tool: "apply_patch", Match: "denied", Effect: gate.EffectDeny},
				{Tool: "apply_patch", Effect: gate.EffectAllow},
			}
			rules = append(rules, mcpsrv.GateRules(mcpsrv.DefaultServerName)...)
			policy, err := gate.LoadPolicy(filepath.Join(t.TempDir(), "policy"), rules...)
			require.NoError(t, err)
			svc := &task.Service{Store: &task.Store{Root: t.TempDir()}, Auth: access.OperatorOnly{}, Gate: &gate.Gate{Policy: policy}}
			tokens := agenttoken.New()
			tokens.Restore("probe", "fixture-agent")
			resolver := mcpsrv.AgentResolver{Tokens: tokens, Alive: func(name string) bool { return name == "probe" }}
			node := mcpsrv.New(nil, resolver, mcpsrv.WithTasks(svc), mcpsrv.WithReportTurn(func(agent string, meta map[string]any) string {
				if agent != "probe" {
					return ""
				}
				return codex.Adapter{}.ReportTurn(meta)
			}))
			metered := false
			book := budget.New([]config.Account{{Name: "team", Metered: &metered}}, nil)
			codex.RunConfiguredCLI(t, mode, &codex.ToolTrial{Handler: node.Handler(), Policy: policy, Schedule: &codex.ScheduleTrial{Service: svc, Budget: book}})
		})
	}
}
