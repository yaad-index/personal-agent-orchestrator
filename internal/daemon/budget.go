package daemon

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	backends "github.com/yaad-index/personal-agent-orchestrator/internal/backend/builtin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/budget"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// accountReader builds the reader a metered account's figure is read by, or
// says the account's agents report it (ADR-0110).
func accountReader(a config.Account) (budget.Reader, error) {
	m, ok := backends.Table().Meters()[a.Reader]
	if !ok {
		return nil, fmt.Errorf("no reader %q in this build", a.Reader)
	}
	if m.Reported {
		return nil, budget.ErrReported
	}
	return m.New(a.Credentials), nil
}

// newBudget returns the node's budget book. An account whose fault lasts, and
// its end, is told to each operator privately (ADR-0035 point 3), never to a
// group: it is the operator's to act on. A read that fails and clears within
// the rechecks is logged only.
// operatorNotifier is all the budget may tell anyone through: each operator,
// privately. Taking no more than this, it cannot reach a group by mistake.
type operatorNotifier interface {
	NotifyOperators(ctx context.Context, m core.Message) (core.Message, error)
}

var _ operatorNotifier = (*comm.Layer)(nil)

func newBudget(ctx context.Context, cfg *config.Config, layer operatorNotifier, reader func(config.Account) (budget.Reader, error)) *budget.Book {
	if reader == nil {
		reader = accountReader
	}
	tell := func(text string) {
		if _, err := layer.NotifyOperators(ctx, core.Message{Sender: "pao", Text: text}); err != nil {
			slog.Warn("could not tell the operator of a budget fault", "error", err)
		}
	}
	var book *budget.Book
	book = budget.New(cfg.Orchestrator.Accounts, reader, budget.WithMaxStale(cfg.Orchestrator.Budget.MaxStale),
		budget.WithRecheck(cfg.Orchestrator.Budget.Recheck), budget.WithNotifyAfter(cfg.Orchestrator.Budget.NotifyAfter),
		budget.WithOverrides(filepath.Join(cfg.Orchestrator.StateDir, budgetOverridesFile)),
		budget.WithFigures(filepath.Join(cfg.Orchestrator.StateDir, budgetFiguresFile)), budget.WithNotices(
			func(s budget.Status) {
				if until, ok := book.Overriding(s.Account); ok {
					tell(fmt.Sprintf("budget: account %q cannot be read (%s). Your budget override holds until %s, so work is still dispatched to its agents without a budget read.", s.Account, s.Fault, until.UTC().Format(time.RFC3339)))
					return
				}
				tell(fmt.Sprintf("budget: account %q cannot be read (%s). No new work is dispatched to its agents until it reads again, or until you place a budget override; running work is not stopped.", s.Account, s.Fault))
			},
			func(s budget.Status) {
				if s.WeeklyOnly {
					tell(fmt.Sprintf("budget: account %q reads again: week %.0f%% left.", s.Account, s.Figure.Week.Left))
					return
				}
				tell(fmt.Sprintf("budget: account %q reads again: week %.0f%% left, five-hour %.0f%% left.", s.Account, s.Figure.Week.Left, s.Figure.FiveHour.Left))
			},
		))
	return book
}

// agentAccount names the account each of this node's agents draws on, so the
// limits its status line reports go to that account's figure (ADR-0110 point
// 5). An agent of another node, or none by that name, has none.
func agentAccount(reg interface {
	Lookup(name string) (core.Profile, core.State, bool)
}) func(string) (string, bool) {
	return func(agent string) (string, bool) {
		p, _, ok := reg.Lookup(agent)
		if !ok || p.Node != "" {
			return "", false
		}
		return p.Account, true
	}
}

// budgetOverridesFile keeps the operator's budget overrides across a restart
// (ADR-0108 point 2).
const budgetOverridesFile = "budget-overrides.json"

// budgetFiguresFile keeps the figures accounts' agents report across a
// restart (ADR-0110 point 5).
const budgetFiguresFile = "budget-figures.json"

// budgetOverrides is the operator's control of budget overrides, served on the
// local channel to the operator alone (ADR-0108 point 3).
type budgetOverrides struct {
	book *budget.Book
	// def is how long an override lasts when the operator gives no time.
	def time.Duration
	now func() time.Time
}

func (o budgetOverrides) Set(account string, d time.Duration) (local.BudgetOverrideJSON, error) {
	if d == 0 {
		d = cmp.Or(o.def, config.DefaultBudgetOverride)
	}
	set, err := o.book.SetOverride(account, o.now().Add(d))
	if err != nil {
		return local.BudgetOverrideJSON{}, err
	}
	return local.BudgetOverrideJSON{SetAt: set.SetAt, Until: set.Until}, nil
}

func (o budgetOverrides) Clear(account string) error {
	if err := o.book.ClearOverride(account); errors.Is(err, budget.ErrNoOverride) {
		return fmt.Errorf("%w: %q", local.ErrNoBudgetOverride, account)
	} else if err != nil {
		return err
	}
	return nil
}

// budgetJSON is every account's budget in the local channel's shape. Headroom
// is judged by the zero rule, every window above 0: an agent's own rule may be
// stricter.
func budgetJSON(b *budget.Book) func() []local.BudgetJSON {
	return func() []local.BudgetJSON {
		var out []local.BudgetJSON
		for _, s := range b.All() {
			j := local.BudgetJSON{Account: s.Account, State: string(s.State), Fault: s.Fault, Unknown: s.Unknown, Bootstrap: s.Bootstrap,
				Retrying: s.Retrying, RetryAt: s.RetryAt, Since: s.Since, Headroom: b.Headroom(s.Account, core.BudgetRule{})}
			if s.Override != nil {
				j.Override = &local.BudgetOverrideJSON{SetAt: s.Override.SetAt, Until: s.Override.Until}
			}
			if s.State == budget.Readable || (s.State == budget.Unknown && !s.ReadAt.IsZero()) {
				j.Week = &local.BudgetWindowJSON{Left: s.Figure.Week.Left, Resets: s.Figure.Week.Resets}
				if !s.WeeklyOnly {
					j.FiveHour = &local.BudgetWindowJSON{Left: s.Figure.FiveHour.Left, Resets: s.Figure.FiveHour.Resets}
				}
				j.ReadAt = s.ReadAt
			}
			out = append(out, j)
		}
		return out
	}
}

// workspaceReader attaches reporting only to live followers. History reads
// must never refresh an allowance.
func workspaceReader(o config.Orchestrator, book *budget.Book) func(core.Profile) core.TranscriptReader {
	meters := backends.Table().Meters()
	return func(p core.Profile) core.TranscriptReader {
		if p.WorkspaceID == "" {
			return nil
		}
		a, ok := o.Account(p.Account)
		if !ok || a.WorkspaceID != p.WorkspaceID {
			return nil
		}
		m := meters[a.Reader]
		if m.Transcript == nil {
			return nil
		}
		return m.Transcript(backend.WorkspaceReports{
			Figure:      func(f core.BudgetFigure, at time.Time) { book.ReportWorkspace(a.Name, a.WorkspaceID, f, at) },
			Unsupported: func(at time.Time) { book.ReportUnsupportedWindows(a.Name, a.WorkspaceID, at) },
			Limited:     func(at time.Time) { book.ReportWorkspaceLimit(a.Name, a.WorkspaceID, at) },
		})
	}
}
