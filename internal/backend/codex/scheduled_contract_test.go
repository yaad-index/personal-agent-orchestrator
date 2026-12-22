//go:build linux && contract && spike

package codex_test

import (
	"net/http"
	"testing"

	"github.com/yaad-index/personal-agent-orchestrator/internal/agenttoken"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend/codex"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mcpsrv"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
)

// The MCP server imports the backend registry. Wire it outside the adapter.
func TestNativeScheduled(t *testing.T) {
	serve := func(svc *task.Service, tokens *agenttoken.Registry, alive func(string) bool) http.Handler {
		resolver := mcpsrv.AgentResolver{Tokens: tokens, Alive: alive}
		return mcpsrv.New(nil, resolver, mcpsrv.WithTasks(svc)).Handler()
	}
	t.Run("complete", func(t *testing.T) { codex.RunNativeScheduled(t, false, serve) })
	t.Run("cancel-during-start", func(t *testing.T) { codex.RunNativeScheduled(t, true, serve) })
}
