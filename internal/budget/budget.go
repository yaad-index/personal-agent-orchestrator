// Package budget keeps each account's budget figure (ADR-0035): the account's
// own limit and remaining, from the provider, never estimated by pao. An
// account is unmetered, readable, unknown, or at fault. A metered account's
// figure is either read by a reader, or reported by the account's own agents
// (ADR-0110). Unreadable budgets stay visible but do not by themselves
// prevent dispatch. Stale reports still use bounded probes.
package budget

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/metrics"
)

// State is what is known of an account's budget.
type State string

const (
	// Unmetered is an account declared to have no budget: its agents are never
	// held back for one (ADR-0035 point 2).
	Unmetered State = "unmetered"
	// Readable is a metered account whose figure was read.
	Readable State = "readable"
	// Fault is a metered account whose figure cannot be read, or a name that
	// is no configured account (ADR-0035 point 3).
	Fault State = "fault"
	// Unknown is an account whose figure its agents report, with none
	// reported yet or the last grown stale (ADR-0110 point 6).
	Unknown State = "unknown"
)

// Window, Figure and Reader are the account reading's shapes, which the
// backend whose login has the budget reads (ADR-0077).
type (
	Window = core.BudgetWindow
	Figure = core.BudgetFigure
	Reader = core.AccountReader
)

// Status is an account's budget as last known.
type Status struct {
	WeeklyOnly bool
	Account    string
	State      State
	Old        bool // reported figure older than maxStale
	// Figure and ReadAt retain the last real reading, if any.
	Figure Figure
	ReadAt time.Time
	// Fault says why the figure cannot be read, when State is Fault.
	Fault string
	// Retrying says why the last read failed when the failure was transient
	// (a rate limit, a server error, a broken connection) and the last good
	// figure is kept meanwhile; RetryAt is when it is read again.
	Retrying string
	RetryAt  time.Time
	// Unknown says why the figure is unknown, when State is Unknown. Figure
	// and ReadAt then hold the last figure reported, if any.
	Unknown string
	// An incompatible observation invalidates headroom without erasing the last figure.
	unsupportedAt time.Time
	limitedAt     time.Time
	// Bootstrap is when the last dispatch went ahead on the account with its
	// figure unknown (ADR-0110 point 6).
	Bootstrap time.Time
	// Since is when the account entered its state.
	Since time.Time
}

// TransientError is a read that failed for a reason that passes; the last
// good figure is kept for a while, and the read tried again later.
type TransientError = core.TransientReadError

// The bounds on retrying a transient failure.
const (
	// DefaultMaxStale is how old a kept figure may grow before the account is at
	// fault, when no other is set.
	DefaultMaxStale = 15 * time.Minute
	// MaxBackoff caps how long a read waits after transient failures.
	MaxBackoff = 30 * time.Minute
	// DefaultRecheck is how soon a failed read is tried again, until the
	// operator is told, when no other is set.
	DefaultRecheck = time.Minute
	// DefaultNotifyAfter is how many reads in a row must fail before the
	// operator is told, when no other is set.
	DefaultNotifyAfter = 5
)

// Book holds every account's status and keeps the metered ones read.
type Book struct {
	loader  config.Loader
	readers map[string]Reader
	now     func() time.Time
	// onFault is called when an account enters a fault, and onClear when it
	// leaves one.
	onFault func(Status)
	onClear func(Status)
	// maxStale is how old a kept figure may grow while reads fail transiently.
	maxStale time.Duration
	// every is the poll interval, the base of the back-off.
	every time.Duration
	// recheck is how soon a failed read is tried again while fewer than
	// notifyAfter reads in a row have failed.
	recheck     time.Duration
	notifyAfter int

	mu       sync.Mutex
	statuses map[string]Status
	// failures counts the transient failures in a row, the back-off's;
	// failedReads every failure in a row, the notice's.
	failures    map[string]int
	failedReads map[string]int
	nextRead    map[string]time.Time
	// told holds the accounts whose fault the operator was told of.
	told map[string]bool
	// reported holds the accounts whose figure their agents report
	// (ADR-0110), bootstrapAt when each last let a dispatch go ahead with its
	// figure unknown, and figureFile where their figures are kept.
	reported    map[string]reportSource
	bootstrapAt map[string]time.Time
	figureFile  string
	savedAt     time.Time
}

// Option configures a Book.
type Option func(*Book)

func WithLoader(loader config.Loader) Option { return func(b *Book) { b.loader = loader } }

// WithClock sets the clock. The default is time.Now.
func WithClock(now func() time.Time) Option { return func(b *Book) { b.now = now } }

// WithMaxStale sets how old a kept figure may grow while reads fail
// transiently before the account is at fault. The default is DefaultMaxStale.
func WithMaxStale(d time.Duration) Option {
	return func(b *Book) {
		if d > 0 {
			b.maxStale = d
		}
	}
}

// WithRecheck sets how soon a failed read is tried again until the operator is
// told. The default is DefaultRecheck.
func WithRecheck(d time.Duration) Option {
	return func(b *Book) {
		if d > 0 {
			b.recheck = d
		}
	}
}

// WithNotifyAfter sets how many reads in a row must fail before the operator
// is told of the fault. The default is DefaultNotifyAfter.
func WithNotifyAfter(n int) Option {
	return func(b *Book) {
		if n > 0 {
			b.notifyAfter = n
		}
	}
}

// WithNotices sets what is called when the operator is told of an account's
// fault, once its reads have failed often enough in a row, and when an
// account whose fault was told reads again.
func WithNotices(onFault, onClear func(Status)) Option {
	return func(b *Book) { b.onFault, b.onClear = onFault, onClear }
}

// New returns a book of the given accounts. A metered account starts at fault,
// "not read yet", until its first read. newReader builds a metered account's
// reader; an error from it leaves that account at fault for good, saying why,
// except ErrReported: that account's figure is reported by its agents, and it
// starts unknown, or at the figure kept from before a restart.
func New(accounts []config.Account, newReader func(config.Account) (Reader, error), opts ...Option) *Book {
	b := &Book{readers: map[string]Reader{}, now: time.Now, statuses: map[string]Status{}, maxStale: DefaultMaxStale, every: time.Minute,
		recheck: DefaultRecheck, notifyAfter: DefaultNotifyAfter,
		failures: map[string]int{}, failedReads: map[string]int{}, nextRead: map[string]time.Time{}, told: map[string]bool{},
		reported: map[string]reportSource{}, bootstrapAt: map[string]time.Time{}}
	for _, o := range opts {
		o(b)
	}
	at := b.now()
	for _, a := range accounts {
		if a.Metered == nil || !*a.Metered {
			b.statuses[a.Name] = Status{Account: a.Name, State: Unmetered, Since: at}
			continue
		}
		r, err := newReader(a)
		if errors.Is(err, ErrReported) {
			source := reportSource{workspace: a.WorkspaceID, weeklyOnly: b.loader.WeeklyOnly(a)}
			b.reported[a.Name] = source
			b.statuses[a.Name] = Status{Account: a.Name, WeeklyOnly: source.weeklyOnly, State: Unknown, Unknown: "no figure reported yet", Since: at}
			continue
		}
		if err != nil {
			b.statuses[a.Name] = Status{Account: a.Name, State: Fault, Fault: err.Error(), Since: at}
			continue
		}
		b.readers[a.Name] = r
		b.statuses[a.Name] = Status{Account: a.Name, State: Fault, Fault: "not read yet", Since: at}
	}
	b.loadFigures()
	return b
}

// Poll reads every metered account that is due. A read that fails for good
// puts the account at fault at once. A transient failure keeps the last good
// figure while it is no older than the stale limit, and puts off the next read
// of that account; past the limit, or with no good figure, it is a fault. The
// next read that succeeds clears either.
//
// A failed read is tried again after the recheck interval, and the operator is
// told of the fault only once that many reads in a row have failed: a failure
// that clears by then is logged only.
func (b *Book) Poll(ctx context.Context) {
	names := make([]string, 0, len(b.readers))
	for n := range b.readers {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		b.expire(n)
		b.mu.Lock()
		due := !b.now().Before(b.nextRead[n])
		b.mu.Unlock()
		if !due {
			continue
		}
		f, err := b.readers[n].Read(ctx)
		b.record(n, f, err)
	}
}

// backoff is how long to wait after the nth transient failure in a row: the
// poll interval, doubled each time, capped, and never less than the endpoint
// asked for.
func (b *Book) backoff(n int, asked time.Duration) time.Duration {
	d := b.every
	for i := 1; i < n && d < MaxBackoff; i++ {
		d *= 2
	}
	d = min(d, MaxBackoff)
	return max(d, asked)
}

func (b *Book) record(name string, f Figure, err error) {
	b.mu.Lock()
	prev := b.statuses[name]
	at := b.now()
	if err != nil {
		b.failedReads[name]++
	} else {
		delete(b.failedReads, name)
	}
	rechecking := err != nil && b.failedReads[name] < b.notifyAfter
	var transient *TransientError
	switch {
	case errors.As(err, &transient):
		metrics.BudgetEvents.Inc(name, EventReadRetrying)
	case err != nil:
		metrics.BudgetEvents.Inc(name, EventReadFailed)
	}
	if transient != nil {
		b.failures[name]++
		wait := max(b.recheck, transient.RetryAfter)
		if !rechecking {
			// The back-off starts over from the poll interval once the
			// rechecks are spent.
			wait = b.backoff(max(1, b.failures[name]-(b.notifyAfter-1)), transient.RetryAfter)
		}
		b.nextRead[name] = at.Add(wait)
		if prev.State == Readable && at.Sub(prev.ReadAt) <= b.maxStale {
			kept := prev
			kept.Retrying, kept.RetryAt = err.Error(), b.nextRead[name]
			b.statuses[name] = kept
			b.mu.Unlock()
			slog.Info("budget: account read failed for now; the last figure is kept", "account", name, "why", err, "read_at", prev.ReadAt, "retry_at", kept.RetryAt)
			return
		}
	} else {
		delete(b.failures, name)
		delete(b.nextRead, name)
		if rechecking {
			b.nextRead[name] = at.Add(b.recheck)
		}
	}
	next := Status{Account: name, Since: prev.Since}
	if err != nil {
		next.State, next.Fault = Fault, err.Error()
		next.Figure, next.ReadAt = prev.Figure, prev.ReadAt
		if transient != nil {
			next.RetryAt = b.nextRead[name]
		}
	} else {
		next.State, next.Figure, next.ReadAt = Readable, f, at
	}
	if next.State != prev.State {
		next.Since = at
	}
	b.statuses[name] = next
	failed := b.failedReads[name]
	b.mu.Unlock()

	switch {
	case next.State == Fault:
		slog.Warn("budget: account figure unreadable", "account", name, "why", next.Fault, "failed_reads", failed, "notify_after", b.notifyAfter)
	case prev.State == Fault && prev.Fault != "not read yet":
		slog.Info("budget: account figure readable again", "account", name)
	}
	b.notice(next)
}

// notice tells the operator of an account's fault once its reads have failed
// notifyAfter times in a row, and of its end when the fault was told: each
// once, never once a poll.
func (b *Book) notice(s Status) {
	b.mu.Lock()
	var fault, clear bool
	switch {
	case s.State == Fault && !b.told[s.Account] && b.failedReads[s.Account] >= b.notifyAfter:
		b.told[s.Account], fault = true, true
	case s.State == Readable && b.told[s.Account]:
		delete(b.told, s.Account)
		clear = true
	}
	b.mu.Unlock()
	if fault && b.onFault != nil {
		b.onFault(s)
	}
	if clear && b.onClear != nil {
		b.onClear(s)
	}
}

// wait is how long Run sleeps after a poll: the poll interval, or less when a
// failed read is rechecked sooner.
func (b *Book) wait() time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	d := b.every
	at := b.now()
	for _, next := range b.nextRead {
		d = min(d, max(next.Sub(at), time.Millisecond))
	}
	return d
}

// Run polls every interval until ctx ends, starting at once.
func (b *Book) Run(ctx context.Context, every time.Duration) {
	// An account whose reader could not be built is at fault for good: say so
	// once, as a read that fails would.
	for _, s := range b.All() {
		if _, reads := b.readers[s.Account]; s.State == Fault && !reads {
			slog.Warn("budget: account figure unreadable", "account", s.Account, "why", s.Fault)
			if b.onFault != nil {
				b.onFault(s)
			}
		}
	}
	if len(b.readers) == 0 {
		return
	}
	if every <= 0 {
		every = time.Minute
	}
	b.mu.Lock()
	b.every = every
	b.recheck = min(b.recheck, every)
	b.mu.Unlock()
	t := time.NewTimer(0)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		b.Poll(ctx)
		t.Reset(b.wait())
	}
}

// Status returns an account's status. A name that is no configured account,
// the empty name of an agent that names none among them, is at fault: an agent
// with no account has no readable budget, never an unmetered one.
func (b *Book) Status(account string) Status {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.status(account)
}

// status requires b.mu.
func (b *Book) status(account string) Status {
	if s, ok := b.statuses[account]; ok {
		return b.withBootstrap(b.aged(s))
	}
	if account == "" {
		return Status{State: Fault, Fault: "the agent names no account"}
	}
	return Status{Account: account, State: Fault, Fault: fmt.Sprintf("account %q is not configured", account)}
}

// aged is s as of now: a figure kept through transient failures that has grown
// older than the stale limit is a fault from that moment, whether or not a read
// has been tried since (ADR-0035 point 3). The caller holds b.mu.
func (b *Book) aged(s Status) Status {
	if s.State == Readable && b.Reports(s.Account) {
		return b.agedReport(s)
	}
	if s.State != Readable || s.Retrying == "" {
		return s
	}
	expires := s.ReadAt.Add(b.maxStale)
	if !b.now().After(expires) {
		return s
	}
	return Status{Account: s.Account, State: Fault, Figure: s.Figure, ReadAt: s.ReadAt, Since: expires, RetryAt: s.RetryAt,
		Fault: fmt.Sprintf("the last good figure, read %s, is older than %s, and reads still fail: %s", s.ReadAt.Format(time.RFC3339), b.maxStale, s.Retrying)}
}

// expire makes the fault of a kept figure past the stale limit the stored
// state, and tells of it, without waiting for the next read: reads have failed
// for the whole stale limit, however few were tried.
func (b *Book) expire(name string) {
	b.mu.Lock()
	prev := b.statuses[name]
	next := b.aged(prev)
	if next.State == prev.State {
		b.mu.Unlock()
		return
	}
	b.statuses[name] = next
	// The figure was kept a moment ago, so this fault is not told yet.
	b.told[name] = true
	b.mu.Unlock()
	slog.Warn("budget: account figure unreadable", "account", name, "why", next.Fault)
	if b.onFault != nil {
		b.onFault(next)
	}
}

// withBootstrap is s with the bootstrap time for its account, if any. The
// caller holds b.mu.
func (b *Book) withBootstrap(s Status) Status {
	s.Bootstrap = b.bootstrapAt[s.Account]
	return s
}

// All returns every account's status, by name.
func (b *Book) All() []Status {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]Status, 0, len(b.statuses))
	for _, s := range b.statuses {
		out = append(out, b.withBootstrap(b.aged(s)))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Account < out[j].Account })
	return out
}

// Headroom checks the agent's rule without taking a stale figure's probe.
// A configured account with no usable reading can dispatch unless a known
// limit still applies. Missing accounts cannot dispatch.
func (b *Book) Headroom(account string, rule core.BudgetRule) bool {
	return b.Preview(account, rule).Allowed
}

// Preview describes the next dispatch without reserving it.
func (b *Book) Preview(account string, rule core.BudgetRule) core.BudgetAdmission {
	return b.admission(account, rule, false)
}

// Admit rechecks headroom at dispatch and reserves a bootstrap if needed.
// The status and reservation must come from the same decision.
func (b *Book) Admit(account string, rule core.BudgetRule) core.BudgetAdmission {
	return b.admission(account, rule, true)
}

func (b *Book) admission(account string, rule core.BudgetRule, reserve bool) core.BudgetAdmission {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.status(account)
	result := core.BudgetAdmission{Rule: "held"}
	switch b.judge(s, rule) {
	case judgedHeadroom:
		result.Allowed = true
		result.Rule = ""
		if s.Old {
			result.Rule = "old figure with room"
		} else if s.State == Readable {
			result.Rule = "fresh figure"
		}
	case judgedUnknown:
		if b.bootstrapFree(account) && (!reserve || b.reserveBootstrap(account)) {
			result.Allowed = true
			result.Bootstrap = true
			result.Rule = "bootstrap"
			if reserve {
				at := b.bootstrapAt[account]
				result.Release = func() { b.releaseBootstrap(account, at) }
			}
		}
	}
	return result
}

// judgement is what an account's status says of work under a rule.
type judgement int

const (
	judgedNone judgement = iota
	judgedHeadroom
	// judgedUnknown is a figure not known well enough to judge: work may go
	// ahead only as the account's bootstrap.
	judgedUnknown
)

func (b *Book) judge(s Status, rule core.BudgetRule) judgement {
	switch s.State {
	case Unmetered:
		return judgedHeadroom
	case Readable, Unknown, Fault:
		if _, configured := b.statuses[s.Account]; !configured {
			return judgedNone
		}
		at := b.now()
		// A terminal usage limit carries no reliable retry interval. Wait
		// one probe interval for a newer figure before trying again.
		if !s.limitedAt.IsZero() && at.Sub(s.limitedAt) < b.maxStale {
			return judgedNone
		}
		// Zero-valued windows before the first read are not measurements.
		if s.ReadAt.IsZero() {
			if s.State == Unknown && s.unsupportedAt.IsZero() {
				return judgedUnknown
			}
			return judgedHeadroom
		}
		unreadable := s.State == Fault || !s.unsupportedAt.IsZero()
		needsProbe := s.State == Unknown
		if s.Old {
			needsProbe = nearFloor(s, rule)
		}
		if s.WeeklyOnly && len(rule.Windows) > 0 && rule.Weighs(core.WindowFiveHour) {
			return judgedNone
		}
		for w, win := range map[string]Window{core.WindowWeek: s.Figure.Week, core.WindowFiveHour: s.Figure.FiveHour} {
			if (s.WeeklyOnly && w == core.WindowFiveHour) || !rule.Weighs(w) || win.Left > rule.Floor {
				continue
			}
			// A stale balance cannot promise headroom, but a reported
			// reset in the future still holds a spent window. Without a
			// reset, stale reports use the bounded probe (ADR-0110).
			if (s.Old || s.State != Readable) && win.Resets.IsZero() && at.Sub(s.ReadAt) > b.maxStale {
				continue
			}
			if (b.Reports(s.Account) || unreadable) && !win.Resets.IsZero() && !at.Before(win.Resets) {
				needsProbe = true
				continue
			}
			return judgedNone
		}
		if needsProbe && !unreadable {
			return judgedUnknown
		}
		return judgedHeadroom
	default:
		return judgedNone
	}
}
