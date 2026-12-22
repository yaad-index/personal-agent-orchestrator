//go:build linux && contract && spike

package codex_test

import (
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/agenttoken"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend/codex"
	"github.com/yaad-index/personal-agent-orchestrator/internal/budget"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mcpsrv"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
)

// The MCP server imports the backend registry. Wire it outside the adapter.
func TestNativeScheduled(t *testing.T) {
	serve := func(svc *task.Service, tokens *agenttoken.Registry, alive func(string) bool) http.Handler {
		resolver := mcpsrv.AgentResolver{Tokens: tokens, Alive: alive}
		return mcpsrv.New(nil, resolver, mcpsrv.WithTasks(svc)).Handler()
	}
	trial := func(t *testing.T, cancel, exhausted, weekly bool) {
		t.Helper()
		now := time.Now().UTC()
		path := filepath.Join(t.TempDir(), "figures.json")
		enabled := true
		reader := "codex-subscription"
		if weekly {
			reader += "-weekly"
		}
		open := func() *budget.Book {
			return budget.New([]config.Account{{Name: "fixture", Metered: &enabled, WorkspaceID: "fixture", Reader: reader}},
				func(config.Account) (budget.Reader, error) { return nil, budget.ErrReported }, budget.WithClock(func() time.Time { return now }), budget.WithMaxStale(time.Hour), budget.WithFigures(path))
		}
		due := now.Add(time.Hour)
		allowance := codex.ScheduledBudget{WeeklyOnly: weekly, Advance: func() { now = now.Add(time.Second) }}
		if exhausted {
			due = now.Add(5 * time.Hour).Truncate(time.Second)
			allowance.Reset = due
		}
		allowance.Restore = func(figure core.BudgetFigure, at time.Time) task.Headroom {
			if exhausted {
				if weekly {
					require.True(t, due.Equal(figure.Week.Resets))
					require.Zero(t, figure.Week.Left)
				} else {
					require.True(t, due.Equal(figure.FiveHour.Resets))
					require.Zero(t, figure.FiveHour.Left)
					require.Equal(t, 85.0, figure.Week.Left)
				}
				now = at
				open().ReportWorkspace("fixture", "fixture", figure, at)
			} else {
				require.True(t, open().Admit("fixture", core.BudgetRule{}).Bootstrap)
			}
			now = due.Add(-time.Second)
			book := open()
			require.Equal(t, weekly, book.Status("fixture").WeeklyOnly)
			require.Equal(t, budget.Unknown, book.Status("fixture").State)
			return book
		}
		codex.RunNativeScheduled(t, cancel, allowance, serve)
		after := open()
		require.True(t, now.Equal(after.Status("fixture").Bootstrap))
		require.False(t, after.Headroom("fixture", core.BudgetRule{}))
	}
	t.Run("weekly-only", func(t *testing.T) { trial(t, false, true, true) })
	t.Run("complete", func(t *testing.T) { trial(t, false, false, false) })
	t.Run("stale-before-reset", func(t *testing.T) { trial(t, false, true, false) })
	t.Run("cancel-during-start", func(t *testing.T) { trial(t, true, false, false) })
}
