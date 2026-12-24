package daemon

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/budget"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

func TestRecoverCallsWithoutReplayingWorkspaceBudget(t *testing.T) {
	enabled := true
	o := config.Orchestrator{Accounts: []config.Account{{Name: "work", WorkspaceID: "one", Metered: &enabled, Reader: "codex-subscription"}}}
	book := budget.New(o.Accounts, compiledBackends().accountReader)
	p := core.Profile{Name: "worker", Account: "work", WorkspaceID: "one"}
	configureRollout(t, t.TempDir(), &p)
	const id = "00000000-0000-7000-8000-000000000001"
	dir := filepath.Join(p.Transcript.Path, "live", "sessions")
	require.NoError(t, os.MkdirAll(dir, 0700))
	file := filepath.Join(dir, "rollout-"+id+".jsonl")
	at := time.Now().UTC().Truncate(time.Second)
	report := func(when time.Time) string {
		return fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":{"limit_id":"codex","primary":{"window_minutes":300,"used_percent":10},"secondary":{"window_minutes":10080,"used_percent":15}}}}`+"\n", when.Format(time.RFC3339))
	}
	meta := fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q,"cwd":%q,"source":"cli"}}`+"\n", id, p.Workdir)
	call := `{"type":"response_item","payload":{"type":"function_call","name":"shell","call_id":"building"}}` + "\n"
	require.NoError(t, os.WriteFile(file, []byte(meta+call+report(at.Add(-time.Minute))), 0600))
	reg := registry.New()
	require.NoError(t, reg.AddTemp(p, registry.TempInfo{OneOff: true}))
	f := followers{ctx: t.Context(), seen: map[string]context.CancelFunc{}, reg: reg, budgetReader: compiledBackends().workspaceReader(o, book), poll: time.Millisecond}
	f.Follow(p)
	defer f.shutdown()
	require.Eventually(t, func() bool { return reg.ActivityKnown(p.Name) }, 3*time.Second, time.Millisecond)
	require.True(t, reg.Calling(p.Name))
	require.Equal(t, budget.Unknown, book.Status(p.Account).State)
	out, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0600)
	require.NoError(t, err)
	_, err = out.WriteString(report(at))
	require.NoError(t, err)
	require.NoError(t, out.Close())
	require.Eventually(t, func() bool { return book.Status(p.Account).ReadAt.Equal(at) }, 3*time.Second, time.Millisecond)
}
