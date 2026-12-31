package budget

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/metrics"
)

// The budget events the metrics count (ADR-0156).
const (
	// EventReadFailed is a read of an account's figure that failed.
	EventReadFailed = "read_failed"
	// EventReadRetrying is a read that failed for a reason that passes, such
	// as a rate limit on the read itself; it is read again after a while.
	EventReadRetrying = "read_retrying"
	// EventLimitReached is an agent of the account ending a turn at a usage
	// or rate limit, as its transcript reported it.
	EventLimitReached = "limit_reached"
)

// ErrReported is what a reader constructor returns for an account whose
// figure is reported by its own agents rather than read (ADR-0110): the book
// then reads nothing for it, and takes the figure from Report.
var ErrReported = errors.New("the account's figure is reported by its agents")

// errNotReported is a report for an account whose figure is read, or that is
// not configured.
var errNotReported = errors.New("the account does not take its figure from its agents")

// Report is what one of an account's agents reported of its budget: the
// figure its backend gave it, if any, and whether the agent has made a model
// call yet. An agent that has made a call and has no figure to give cannot
// report one in principle (ADR-0110 point 7).
type Report = core.BudgetReport

// saveEvery is how often an unchanged figure is written again, so the time it
// was reported at, kept across a restart, is never more than this behind.
const saveEvery = time.Minute

// noLimits is the fault of an account whose agents make model calls and are
// given no limits for it.
const noLimits = "its agent's model calls carry no rate limits: the login is not a subscription that has them, or this backend does not give them to pao"

// WithFigures keeps the figures an account's agents report in path, so a
// restart does not make a known account unknown (ADR-0110 point 5).
func WithFigures(path string) Option { return func(b *Book) { b.figureFile = path } }

// reportSource holds the account binding independently of transient status.
type reportSource struct {
	workspace  string
	weeklyOnly bool
}

// Reports says whether account's figure is reported by its agents.
func (b *Book) Reports(account string) bool { _, ok := b.reported[account]; return ok }

// Report records what one of account's agents reported. The account's figure
// is the freshest any of its agents gave (point 5). An agent that made a model
// call and was given no figure puts an account with no figure known at fault
// (point 7); one that has not called yet tells nothing.
func (b *Book) Report(account string, r Report) error {
	if !b.Reports(account) || b.reported[account].workspace != "" {
		return fmt.Errorf("account %q: %w", account, errNotReported)
	}
	if r.Figure != nil {
		for _, w := range []Window{r.Figure.Week, r.Figure.FiveHour} {
			if w.Left < 0 || w.Left > 100 {
				return fmt.Errorf("a share left of %v is outside 0-100", w.Left)
			}
		}
		b.reportFigure(account, *r.Figure, time.Time{})
		return nil
	}
	if r.Called {
		b.reportNoLimits(account)
	}
	return nil
}

// ReportWorkspace accepts only fresh observations from the bound workspace.
func (b *Book) ReportWorkspace(account, workspace string, f Figure, at time.Time) {
	if workspace == "" || b.reported[account].workspace != workspace || at.IsZero() {
		return
	}
	for _, w := range []Window{f.Week, f.FiveHour} {
		if !(w.Left >= 0 && w.Left <= 100) {
			return
		}
	}
	b.reportFigure(account, f, at)
}

// ReportWorkspaceLimit bounds retries after the provider ends a turn for
// a usage or rate limit. Retain the last measured windows and their reset times.
func (b *Book) ReportWorkspaceLimit(account, workspace string, at time.Time) {
	if workspace == "" || b.reported[account].workspace != workspace || at.IsZero() {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	s := b.statuses[account]
	if at.After(now) || now.Sub(at) > b.maxStale || at.Before(s.ReadAt) || at.Before(s.unsupportedAt) || !at.After(s.limitedAt) {
		return
	}
	b.statuses[account] = limitedStatus(s, at)
	metrics.BudgetEvents.Inc(account, EventLimitReached)
	if err := b.saveFigures(); err != nil {
		slog.Warn("budget: could not keep usage limit status", "account", account, "error", err)
	}
}

func limitedStatus(s Status, at time.Time) Status {
	s.unsupportedAt = time.Time{}
	s.State, s.Since, s.limitedAt = Unknown, at, at
	s.Unknown = "the provider ended a turn at a usage limit or rate limit"
	return s
}

// ReportUnsupportedWindows records an incompatible account-wide observation.
// Dispatch proceeds unless an earlier limit still holds work.
func (b *Book) ReportUnsupportedWindows(account, workspace string, at time.Time) {
	if workspace == "" || b.reported[account].workspace != workspace || at.IsZero() {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	s := b.statuses[account]
	if at.After(now) || now.Sub(at) > b.maxStale || !at.After(s.ReadAt) || !at.After(s.unsupportedAt) || !at.After(s.limitedAt) {
		return
	}
	first := s.unsupportedAt.IsZero()
	b.statuses[account] = unsupportedStatus(s, at)
	if first || at.Sub(b.savedAt) >= saveEvery {
		if err := b.saveFigures(); err != nil {
			slog.Warn("budget: could not keep unsupported window status", "account", account, "error", err)
		}
	}
}

func unsupportedStatus(s Status, at time.Time) Status {
	if s.unsupportedAt.IsZero() {
		s.Since = at
	}
	s.State = Unknown
	s.Unknown = "unsupported allowance windows for the configured reader"
	s.unsupportedAt = at
	return s
}

func (b *Book) reportFigure(account string, f Figure, at time.Time) {
	b.mu.Lock()
	now := b.now()
	current := b.statuses[account]
	if at.IsZero() {
		at = now
	} else if at.After(now) || now.Sub(at) > b.maxStale || !at.After(current.ReadAt) || at.Before(current.unsupportedAt) || !at.After(current.limitedAt) {
		b.mu.Unlock()
		return
	}
	prev := b.aged(current)
	next := Status{Account: account, WeeklyOnly: b.reported[account].weeklyOnly, State: Readable, Figure: f, ReadAt: at, Since: prev.Since}
	if prev.State != Readable {
		next.Since = at
	}
	b.statuses[account] = next
	var err error
	if prev.State != Readable || prev.Figure != f || at.Sub(b.savedAt) >= saveEvery {
		err = b.saveFigures()
	}
	b.mu.Unlock()
	if err != nil {
		slog.Warn("budget: the reported figures could not be kept; a restart finds this account unknown", "account", account, "error", err)
	}
	switch prev.State {
	case Readable:
	case Fault:
		slog.Info("budget: account figure reported again", "account", account)
	default:
		if next.WeeklyOnly {
			slog.Info("budget: account figure reported", "account", account, "week_left", f.Week.Left)
			break
		}
		slog.Info("budget: account figure reported", "account", account, "week_left", f.Week.Left, "five_hour_left", f.FiveHour.Left)
	}
	b.notice(next)
}

func (b *Book) reportNoLimits(account string) {
	b.mu.Lock()
	prev := b.aged(b.statuses[account])
	if prev.State != Unknown {
		// A known figure stands, and a fault already said so.
		b.mu.Unlock()
		return
	}
	next := Status{Account: account, WeeklyOnly: b.reported[account].weeklyOnly, State: Fault, Figure: prev.Figure, ReadAt: prev.ReadAt, Fault: noLimits, Since: b.now()}
	b.statuses[account] = next
	b.told[account] = true
	b.mu.Unlock()
	slog.Warn("budget: account figure unreadable", "account", account, "why", next.Fault)
	if b.onFault != nil {
		b.onFault(next)
	}
}

const staleMargin = 5 // percentage points above each weighed floor

func nearFloor(s Status, rule core.BudgetRule) bool {
	return rule.Weighs(core.WindowWeek) && s.Figure.Week.Left <= rule.Floor+staleMargin ||
		!s.WeeklyOnly && rule.Weighs(core.WindowFiveHour) && s.Figure.FiveHour.Left <= rule.Floor+staleMargin
}

// agedReport uses the default floor for display. Admission rechecks the agent rule.
// The caller holds b.mu.
func (b *Book) agedReport(s Status) Status {
	stale := s.ReadAt.Add(b.maxStale)
	if !b.now().After(stale) {
		return s
	}
	s.Old = true
	if !nearFloor(s, core.BudgetRule{}) {
		return s
	}
	return Status{Old: true, Account: s.Account, WeeklyOnly: s.WeeklyOnly, State: Unknown, Figure: s.Figure, ReadAt: s.ReadAt, Since: stale,
		Unknown: fmt.Sprintf("the last figure, reported %s, is older than %s", s.ReadAt.UTC().Format(time.RFC3339), b.maxStale)}
}

// bootstrapFree reports whether account may let a dispatch go ahead with its
// figure unknown: none has in the last stale limit. The caller holds b.mu.
func (b *Book) bootstrapFree(account string) bool {
	at, ok := b.bootstrapAt[account]
	return !ok || b.now().Sub(at) >= b.maxStale
}

// releaseBootstrap cannot undo a later dispatch after the interval elapsed.
func (b *Book) releaseBootstrap(account string, at time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.bootstrapAt[account] != at {
		return
	}
	delete(b.bootstrapAt, account)
	if err := b.saveFigures(); err != nil {
		slog.Warn("budget: cannot persist bootstrap release", "account", account, "error", err)
	}
}

// reserveBootstrap records the next dispatch before work starts. A failed
// write must leave the slot available for a later retry. The caller holds b.mu.
func (b *Book) reserveBootstrap(account string) bool {
	at := b.now()
	previous, had := b.bootstrapAt[account]
	b.bootstrapAt[account] = at
	if err := b.saveFigures(); err != nil {
		if had {
			b.bootstrapAt[account] = previous
		} else {
			delete(b.bootstrapAt, account)
		}
		slog.Warn("budget: cannot save the bootstrap, dispatch held", "account", account, "error", err)
		return false
	}
	slog.Warn("budget: a dispatch goes ahead with the account's figure unknown, to fetch one", "account", account, "next_at", at.Add(b.maxStale))
	return true
}

// keptFigure is a reported figure as it is kept across a restart.
type keptFigure struct {
	LimitedAt     time.Time  `json:"limited_at,omitzero"`
	UnsupportedAt time.Time  `json:"unsupported_at,omitzero"`
	WeeklyOnly    bool       `json:"weekly_only,omitempty"`
	Bootstrap     time.Time  `json:"bootstrap,omitzero"`
	WorkspaceID   string     `json:"workspace_id,omitempty"`
	Week          keptWindow `json:"week"`
	FiveHour      keptWindow `json:"five_hour"`
	ReadAt        time.Time  `json:"read_at"`
}

type keptWindow struct {
	Left   float64   `json:"left"`
	Resets time.Time `json:"resets,omitzero"`
}

// loadFigures reads the kept figures of the accounts whose agents report
// them. One for an account that no longer does is dropped. A file that
// cannot be read leaves every such account unknown, with no measured limit to enforce.
func (b *Book) loadFigures() {
	if b.figureFile == "" {
		return
	}
	raw, err := os.ReadFile(b.figureFile)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	var kept map[string]keptFigure
	if err == nil {
		err = json.Unmarshal(raw, &kept)
	}
	if err != nil {
		slog.Error("budget: the reported figures could not be read; those accounts start unknown", "file", b.figureFile, "error", err)
		return
	}
	names := make([]string, 0, len(kept))
	for n := range kept {
		names = append(names, n)
	}
	sort.Strings(names)
	dropped := false
	for _, n := range names {
		k := kept[n]
		if !b.Reports(n) || b.reported[n].workspace != k.WorkspaceID {
			dropped = true
			continue
		}
		if !k.Bootstrap.IsZero() {
			b.bootstrapAt[n] = k.Bootstrap
		}
		// A reservation and a terminal limit survive reader changes.
		if k.WeeklyOnly != b.reported[n].weeklyOnly {
			if !k.LimitedAt.IsZero() {
				b.statuses[n] = limitedStatus(b.statuses[n], k.LimitedAt)
			}
			continue
		}
		s := b.statuses[n]
		if !k.ReadAt.IsZero() {
			s.State, s.ReadAt, s.Since, s.Unknown = Readable, k.ReadAt, k.ReadAt, ""
			s.Figure = Figure{
				Week:     Window{Left: k.Week.Left, Resets: k.Week.Resets},
				FiveHour: Window{Left: k.FiveHour.Left, Resets: k.FiveHour.Resets},
			}
			slog.Info("budget: account figure kept from before the restart", "account", n, "read_at", k.ReadAt)
		}
		if !k.LimitedAt.IsZero() && !k.LimitedAt.Before(k.ReadAt) {
			s = limitedStatus(s, k.LimitedAt)
		}
		if k.UnsupportedAt.After(k.ReadAt) && k.UnsupportedAt.After(k.LimitedAt) {
			s = unsupportedStatus(s, k.UnsupportedAt)
		}
		b.statuses[n] = s
	}
	if dropped {
		if err := b.saveFigures(); err != nil {
			slog.Warn("budget: the reported figures could not be rewritten", "error", err)
		}
	}
}

// saveFigures writes the reported figures to their file, whole or not at all.
// The caller holds b.mu.
func (b *Book) saveFigures() error {
	if b.figureFile == "" {
		return nil
	}
	kept := map[string]keptFigure{}
	for n, source := range b.reported {
		s := b.statuses[n]
		if s.ReadAt.IsZero() && s.limitedAt.IsZero() && s.unsupportedAt.IsZero() && b.bootstrapAt[n].IsZero() {
			continue
		}
		kept[n] = keptFigure{
			LimitedAt: s.limitedAt, UnsupportedAt: s.unsupportedAt, WeeklyOnly: source.weeklyOnly,
			Bootstrap: b.bootstrapAt[n], WorkspaceID: source.workspace, ReadAt: s.ReadAt,
			Week:     keptWindow{Left: s.Figure.Week.Left, Resets: s.Figure.Week.Resets},
			FiveHour: keptWindow{Left: s.Figure.FiveHour.Left, Resets: s.Figure.FiveHour.Resets},
		}
	}
	raw, err := json.Marshal(kept)
	if err != nil {
		return err
	}
	if err := writeWhole(b.figureFile, ".budget-figures-*", raw); err != nil {
		return err
	}
	b.savedAt = b.now()
	return nil
}

// writeWhole writes raw to path through a private temporary file beside it,
// so the file is whole or not there at all.
func writeWhole(path, pattern string, raw []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), pattern)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
