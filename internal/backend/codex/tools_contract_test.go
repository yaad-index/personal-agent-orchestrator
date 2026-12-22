//go:build contract

package codex_test

import (
	"context"
	"encoding/json"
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
	if upstream.AgentOf(ctx) != "probe" || name != "search__query" || json.Unmarshal(args, &in) != nil || in.Q != "allowed" {
		p.t.Error("unexpected upstream call")
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "granted-result"}}}, nil
}

func TestConfiguredTools(t *testing.T) {
	for _, bin := range []string{"codex", "tmux", "zstd"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip(bin + " missing")
		}
	}
	for _, mode := range []string{"tools", "tools-api"} {
		t.Run(mode, func(t *testing.T) {
			proxy := &probeProxy{t: t}
			var revoked atomic.Bool
			auth := access.Matrix{Carries: func(agent string) []string {
				if agent == "probe" && !revoked.Load() {
					return []string{"research"}
				}
				return nil
			}}
			tokens := agenttoken.New()
			tokens.Restore("probe", "fixture-agent")
			resolver := mcpsrv.AgentResolver{Tokens: tokens, Alive: func(name string) bool { return name == "probe" }}
			rules := []gate.Rule{
				{Tool: "mcp__pao__search__query", Match: "hook-block", Effect: gate.EffectDeny},
				{Tool: "pao.search__query", Match: "service-block", Effect: gate.EffectDeny},
				{Tool: "pao.search__query", Match: "allowed|revoked", Effect: gate.EffectAllow},
			}
			rules = append(rules, mcpsrv.GateRules(mcpsrv.DefaultServerName, proxy.Tools(t.Context())...)...)
			policy, err := gate.LoadPolicy(filepath.Join(t.TempDir(), "policy"), rules...)
			require.NoError(t, err)
			node := mcpsrv.New(nil, resolver, mcpsrv.WithProxy(proxy), mcpsrv.WithAuthorizer(auth), mcpsrv.WithGate(&gate.Gate{Policy: policy}))
			codex.RunConfiguredCLI(t, mode, &codex.ToolTrial{Handler: node.Handler(), Policy: policy, Revoke: func() { revoked.Store(true) }})
			require.Equal(t, int32(1), proxy.calls.Load())
		})
	}
}

func TestConfiguredSchedule(t *testing.T) {
	for _, bin := range []string{"codex", "tmux", "zstd"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip(bin + " missing")
		}
	}
	for _, mode := range []string{"schedule", "schedule-api"} {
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
			node := mcpsrv.New(nil, resolver, mcpsrv.WithTasks(svc))
			metered := false
			book := budget.New([]config.Account{{Name: "team", Metered: &metered}}, nil)
			codex.RunConfiguredCLI(t, mode, &codex.ToolTrial{Handler: node.Handler(), Policy: policy, Schedule: &codex.ScheduleTrial{Service: svc, Budget: book}})
		})
	}
}
