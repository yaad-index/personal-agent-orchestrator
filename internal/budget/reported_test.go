package budget

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// reportedBook is a book whose account "sub" takes its figure from its agents
// (ADR-0110), "read" from a reader, and "local" is unmetered.
func reportedBook(t *testing.T, file string, c *clock) (*Book, *notices) {
	t.Helper()
	n := &notices{}
	b := New([]config.Account{metered("sub"), metered("read"), unmetered("local")}, func(a config.Account) (Reader, error) {
		if a.Name == "sub" {
			return nil, ErrReported
		}
		return &fakeReader{f: fig(50, 50)}, nil
	}, WithClock(c.Now), WithMaxStale(15*time.Minute), WithFigures(file),
		WithNotices(func(s Status) { n.faults = append(n.faults, s.Account+": "+s.Fault) }, func(s Status) { n.clears = append(n.clears, s.Account) }))
	return b, n
}

// restarted is the book a restart at c's time finds in file.
func restarted(t *testing.T, file string, c *clock) *Book {
	t.Helper()
	b, _ := reportedBook(t, file, c)
	return b
}

func reported(week, five float64) Report {
	f := fig(week, five)
	return Report{Figure: &f, Called: true}
}

func TestNeverReportedAccountNeedsNoReservation(t *testing.T) {
	b, _ := reportedBook(t, "", &clock{now: t0})
	rule := core.BudgetRule{Floor: 99}
	for range 3 {
		require.True(t, b.Headroom("sub", rule))
		require.Equal(t, core.BudgetAdmission{Allowed: true}, b.Admit("sub", rule))
	}
	require.Zero(t, b.Status("sub").Bootstrap)
	require.NoError(t, b.Report("sub", reported(0, 0)))
	require.False(t, b.Headroom("sub", rule))
	require.False(t, b.Admit("sub", rule).Allowed)
}

func TestUnsupportedReaderFailsOpenAcrossRestart(t *testing.T) {
	c := &clock{now: t0}
	path := filepath.Join(t.TempDir(), "figures")
	a := metered("work")
	a.WorkspaceID = "one"
	open := func() *Book {
		return New([]config.Account{a}, func(config.Account) (Reader, error) { return nil, ErrReported }, WithClock(c.Now), WithFigures(path))
	}
	b := open()
	b.ReportUnsupportedWindows("work", "one", c.Now())
	rule := core.BudgetRule{Floor: 10}
	b = open()
	require.Contains(t, b.Status("work").Unknown, "unsupported")
	require.Zero(t, b.Status("work").ReadAt)
	for range 3 {
		require.True(t, b.Headroom("work", rule))
		require.Equal(t, core.BudgetAdmission{Allowed: true}, b.Admit("work", rule))
	}
	c.add(time.Second)
	b.ReportWorkspace("work", "one", fig(10, 80), c.Now())
	require.False(t, b.Admit("work", rule).Allowed)
	c.add(time.Second)
	b.ReportUnsupportedWindows("work", "one", c.Now())
	require.False(t, open().Headroom("work", rule))
}

func TestAReportedFigureGatesByTheAgentsRule(t *testing.T) {
	c := &clock{now: t0}
	b, _ := reportedBook(t, "", c)
	require.NoError(t, b.Report("sub", reported(60, 20)))
	s := b.Status("sub")
	assert.Equal(t, Readable, s.State)
	assert.Equal(t, fig(60, 20), s.Figure)
	assert.Equal(t, t0, s.ReadAt)
	assert.True(t, b.Headroom("sub", core.BudgetRule{}))
	assert.True(t, b.Headroom("sub", core.BudgetRule{Windows: []string{core.WindowWeek}, Floor: 30}))
	assert.False(t, b.Headroom("sub", core.BudgetRule{Floor: 30}), "five-hour at 20 is under the floor")
	assert.False(t, b.Admit("sub", core.BudgetRule{}).Bootstrap, "a known figure takes no bootstrap")
	assert.False(t, b.Admit("sub", core.BudgetRule{Floor: 30}).Bootstrap, "nor does a known exhausted one")
	assert.True(t, b.Status("sub").Bootstrap.IsZero())
}

// A window at its floor holds work until its reset; once the reset has passed
// the harness has dropped it, and the figure is unknown: one dispatch goes
// ahead to learn the new one (ADR-0110 point 6, 0108 point 1).
func TestAnExhaustedWindowHoldsWorkUntilItsReset(t *testing.T) {
	c := &clock{now: t0}
	b, _ := reportedBook(t, "", c)
	f := Figure{Week: Window{Left: 40, Resets: t0.Add(72 * time.Hour)}, FiveHour: Window{Left: 0, Resets: t0.Add(10 * time.Minute)}}
	require.NoError(t, b.Report("sub", Report{Figure: &f, Called: true}))
	assert.False(t, b.Headroom("sub", core.BudgetRule{}))
	assert.False(t, b.Admit("sub", core.BudgetRule{}).Bootstrap, "a readable exhausted window always gates")
	assert.True(t, b.Headroom("sub", core.BudgetRule{Windows: []string{core.WindowWeek}}), "a rule that weighs only the week is not held")

	c.add(10 * time.Minute)
	assert.Equal(t, Readable, b.Status("sub").State, "the figure is not stale yet")
	assert.True(t, b.Headroom("sub", core.BudgetRule{}), "past the reset: unknown, the bootstrap is free")
	assert.True(t, b.Admit("sub", core.BudgetRule{}).Bootstrap)
	assert.False(t, b.Headroom("sub", core.BudgetRule{}))

	// Past its reset, but the week, not reset, is exhausted too: still held.
	c2 := &clock{now: t0}
	b2, _ := reportedBook(t, "", c2)
	both := Figure{Week: Window{Left: 0, Resets: t0.Add(72 * time.Hour)}, FiveHour: Window{Left: 0, Resets: t0.Add(time.Minute)}}
	require.NoError(t, b2.Report("sub", Report{Figure: &both, Called: true}))
	c2.add(2 * time.Minute)
	assert.False(t, b2.Headroom("sub", core.BudgetRule{}), "one window reset does not free a still-exhausted other")
}

// A figure no agent has refreshed within the stale limit is unknown from that
// moment, kept to show; a fresh report makes it known again.
func TestAStaleReportedFigureIsUnknown(t *testing.T) {
	c := &clock{now: t0}
	b, n := reportedBook(t, "", c)
	require.NoError(t, b.Report("sub", reported(0, 0)))
	assert.False(t, b.Headroom("sub", core.BudgetRule{}))
	c.add(15 * time.Minute)
	assert.Equal(t, Readable, b.Status("sub").State, "at the limit, still known")
	c.add(time.Second)
	s := b.Status("sub")
	assert.Equal(t, Unknown, s.State)
	assert.Equal(t, fig(0, 0), s.Figure, "the last figure is kept to show")
	assert.Equal(t, t0, s.ReadAt)
	assert.Contains(t, s.Unknown, "is older than 15m0s")
	assert.True(t, b.Headroom("sub", core.BudgetRule{}), "stale is unknown: the bootstrap is free, so a spent account is probed once")

	require.NoError(t, b.Report("sub", reported(70, 70)))
	assert.Equal(t, Readable, b.Status("sub").State)
	assert.Empty(t, n.faults)
	assert.Empty(t, n.clears, "unknown was never told, so its end is not either")
}

// The account's figure is the freshest any of its agents gave (point 5).
func TestTheFreshestReportIsTheAccountsFigure(t *testing.T) {
	c := &clock{now: t0}
	b, _ := reportedBook(t, "", c)
	require.NoError(t, b.Report("sub", reported(80, 80)))
	c.add(time.Minute)
	require.NoError(t, b.Report("sub", reported(30, 10)))
	assert.Equal(t, fig(30, 10), b.Status("sub").Figure)
	assert.Equal(t, t0.Add(time.Minute), b.Status("sub").ReadAt)
}

// An agent that has made model calls and is given no limits shows the
// account's figure cannot be had in principle: a fault, told, which a figure
// clears when reports resume.
func TestCallsWithNoLimitsAreAFault(t *testing.T) {
	c := &clock{now: t0}
	b, n := reportedBook(t, "", c)
	require.NoError(t, b.Report("sub", Report{}))
	assert.Equal(t, Unknown, b.Status("sub").State, "no call yet tells nothing")

	require.NoError(t, b.Report("sub", Report{Called: true}))
	s := b.Status("sub")
	assert.Equal(t, Fault, s.State)
	assert.Equal(t, noLimits, s.Fault)
	assert.Equal(t, []string{"sub: " + noLimits}, n.faults)
	assert.True(t, b.Headroom("sub", core.BudgetRule{}))
	assert.False(t, b.Admit("sub", core.BudgetRule{}).Bootstrap)
	require.NoError(t, b.Report("sub", Report{Called: true}))
	assert.Len(t, n.faults, 1, "told once")

	require.NoError(t, b.Report("sub", reported(50, 50)))
	assert.Equal(t, Readable, b.Status("sub").State)
	assert.Equal(t, []string{"sub"}, n.clears)
}

// One agent with no limits does not undo the figure another just gave.
func TestCallsWithNoLimitsLeaveAKnownFigure(t *testing.T) {
	c := &clock{now: t0}
	b, n := reportedBook(t, "", c)
	require.NoError(t, b.Report("sub", reported(50, 50)))
	require.NoError(t, b.Report("sub", Report{Called: true}))
	assert.Equal(t, Readable, b.Status("sub").State)
	assert.Empty(t, n.faults)
}

// Only an account whose agents report its figure takes a report, and only a
// share a window can have.
func TestAReportIsRefusedWhereItDoesNotBelong(t *testing.T) {
	c := &clock{now: t0}
	b, _ := reportedBook(t, "", c)
	for _, account := range []string{"read", "local", "gone", ""} {
		assert.ErrorIs(t, b.Report(account, reported(1, 1)), errNotReported, account)
	}
	for _, f := range []Figure{fig(101, 1), fig(1, -1)} {
		assert.ErrorContains(t, b.Report("sub", Report{Figure: &f}), "outside 0-100")
	}
	assert.Equal(t, Unknown, b.Status("sub").State)
}

// A reported figure, and the time it was reported, survive a restart, so a
// known account stays known and a stale one is unknown at once (point 5).
func TestAReportedFigureIsKeptAcrossARestart(t *testing.T) {
	file := filepath.Join(t.TempDir(), "budget-figures.json")
	c := &clock{now: t0}
	b, _ := reportedBook(t, file, c)
	f := Figure{Week: Window{Left: 40, Resets: t0.Add(72 * time.Hour)}, FiveHour: Window{Left: 5, Resets: t0.Add(time.Hour)}}
	require.NoError(t, b.Report("sub", Report{Figure: &f, Called: true}))
	info, err := os.Stat(file)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	c.add(5 * time.Minute)
	again, _ := reportedBook(t, file, c)
	s := again.Status("sub")
	assert.Equal(t, Readable, s.State)
	assert.True(t, f.Week.Resets.Equal(s.Figure.Week.Resets))
	assert.InDelta(t, 5, s.Figure.FiveHour.Left, 0)
	assert.True(t, t0.Equal(s.ReadAt), "its own time, not the restart's")
	assert.False(t, again.Headroom("sub", core.BudgetRule{Floor: 10}), "known, so it gates")

	c.add(11 * time.Minute)
	assert.Equal(t, Unknown, restarted(t, file, c).Status("sub").State, "stale while the node was down")
}

// A figure kept for an account that no longer takes reports is dropped, and
// a file that cannot be read leaves the account unknown, which bootstraps.
func TestKeptFiguresThatNoLongerApplyAreDropped(t *testing.T) {
	file := filepath.Join(t.TempDir(), "budget-figures.json")
	require.NoError(t, os.WriteFile(file, []byte(`{"read":{"week":{"left":1},"five_hour":{"left":1},"read_at":"2026-12-18T18:00:00Z"},"sub":{"week":{"left":2},"five_hour":{"left":3},"read_at":"2026-12-18T18:00:00Z"}}`), 0o600))
	c := &clock{now: t0}
	b, _ := reportedBook(t, file, c)
	assert.Equal(t, fig(2, 3), b.Status("sub").Figure)
	assert.Equal(t, Fault, b.Status("read").State, "a read account is never set from the file")
	raw, err := os.ReadFile(file)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), `"read"`)

	require.NoError(t, os.WriteFile(file, []byte("{not json"), 0o600))
	assert.Equal(t, Unknown, restarted(t, file, c).Status("sub").State)
}

// A figure that cannot be kept is still the account's: only a restart loses it.
func TestAFigureThatCannotBeKeptStillCounts(t *testing.T) {
	c := &clock{now: t0}
	b, _ := reportedBook(t, filepath.Join(t.TempDir(), "missing-dir", "budget-figures.json"), c)
	require.NoError(t, b.Report("sub", reported(50, 50)))
	assert.Equal(t, Readable, b.Status("sub").State)
}

// An unchanged figure is written again at most once a minute, so the kept
// time trails the real one by no more than that.
func TestAnUnchangedFigureIsWrittenAtMostOnceAMinute(t *testing.T) {
	file := filepath.Join(t.TempDir(), "budget-figures.json")
	c := &clock{now: t0}
	b, _ := reportedBook(t, file, c)
	require.NoError(t, b.Report("sub", reported(50, 50)))
	c.add(30 * time.Second)
	require.NoError(t, b.Report("sub", reported(50, 50)))
	c.add(10 * time.Second)
	assert.True(t, t0.Equal(restarted(t, file, c).Status("sub").ReadAt), "unchanged within a minute: not written")
	require.NoError(t, b.Report("sub", reported(49, 50)))
	assert.True(t, t0.Add(40*time.Second).Equal(restarted(t, file, c).Status("sub").ReadAt), "changed: written")
	c.add(time.Minute)
	require.NoError(t, b.Report("sub", reported(49, 50)))
	assert.True(t, c.Now().Equal(restarted(t, file, c).Status("sub").ReadAt), "a minute on: written")
}

// The figure's polling machinery never touches a reported account.
func TestAReportedAccountIsNeverPolled(t *testing.T) {
	c := &clock{now: t0}
	b, _ := reportedBook(t, "", c)
	assert.Len(t, b.readers, 1, "only the read account has a reader")
	_, has := b.readers["sub"]
	assert.False(t, has)
}

func TestWorkspaceObservationLifetime(t *testing.T) {
	c := &clock{now: t0}
	file := filepath.Join(t.TempDir(), "figures")
	open := func(id string) *Book {
		a := metered("work")
		a.WorkspaceID = id
		return New([]config.Account{a}, func(config.Account) (Reader, error) { return nil, ErrReported }, WithClock(c.Now), WithMaxStale(time.Hour), WithFigures(file))
	}
	b := open("one")
	require.Error(t, b.Report("work", reported(1, 1)))
	b.ReportUnsupportedWindows("work", "two", t0)
	b.ReportWorkspace("work", "two", fig(1, 1), t0)
	for _, at := range []time.Time{t0.Add(time.Hour), t0.Add(-2 * time.Hour), {}} {
		b.ReportWorkspace("work", "one", fig(1, 1), at)
		b.ReportUnsupportedWindows("work", "one", at)
	}
	require.Equal(t, Unknown, b.Status("work").State)
	require.Contains(t, b.Status("work").Unknown, "no figure")
	at := t0.Add(-time.Minute)
	b.ReportWorkspace("work", "one", fig(42, 56), at)
	b.ReportWorkspace("work", "one", fig(1, 1), at.Add(-time.Minute))
	b.ReportUnsupportedWindows("work", "one", at.Add(-time.Second))
	saved := open("one").Status("work")
	require.Equal(t, Readable, saved.State)
	require.Equal(t, fig(42, 56), saved.Figure)
	require.True(t, at.Equal(saved.ReadAt))
	require.Equal(t, Unknown, open("two").Status("work").State)
	c.now = t0.Add(time.Hour)
	require.Equal(t, Unknown, b.Status("work").State)
}

func TestStaleAllowanceReservationSurvivesRestart(t *testing.T) {
	c := &clock{now: t0}
	path := filepath.Join(t.TempDir(), "figures.json")
	open := func(workspace string) *Book {
		work, other := metered("work"), metered("other")
		work.WorkspaceID, other.WorkspaceID = workspace, "two"
		return New([]config.Account{work, other}, func(config.Account) (Reader, error) { return nil, ErrReported }, WithClock(c.Now), WithMaxStale(time.Hour), WithFigures(path))
	}
	b := open("one")
	rule := core.BudgetRule{}
	b.ReportWorkspace("work", "one", fig(80, 40), c.Now())
	b.ReportWorkspace("other", "two", fig(80, 40), c.Now())
	c.add(2 * time.Hour)
	probeAt := c.Now()
	results := make(chan core.BudgetAdmission, 16)
	for range cap(results) {
		go func() { results <- b.Admit("work", rule) }()
	}
	allowed := 0
	for range cap(results) {
		r := <-results
		require.Equal(t, r.Allowed, r.Bootstrap)
		if r.Allowed {
			allowed++
		}
	}
	require.Equal(t, 1, allowed)
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0600), info.Mode().Perm())
	c.add(time.Hour - time.Second)
	b = open("one")
	s := b.Status("work")
	require.Equal(t, Unknown, s.State)
	require.True(t, t0.Equal(s.ReadAt))
	require.True(t, probeAt.Equal(s.Bootstrap))
	require.False(t, b.Admit("work", rule).Allowed)
	require.True(t, b.Admit("other", rule).Allowed)
	c.add(time.Second)
	b = open("one")
	require.True(t, b.Admit("work", rule).Bootstrap)
	require.False(t, b.Admit("other", rule).Allowed)
	b.ReportWorkspace("work", "one", fig(80, 40), c.Now())
	b = open("one")
	require.Equal(t, core.BudgetAdmission{Allowed: true}, b.Admit("work", rule))
	require.True(t, c.Now().Equal(b.Status("work").Bootstrap))
	b = open("three")
	require.True(t, b.Status("work").Bootstrap.IsZero())
	require.Equal(t, core.BudgetAdmission{Allowed: true}, b.Admit("work", rule))
	require.False(t, b.Admit("other", rule).Allowed)
}

func TestBootstrapSaveFailureHoldsDispatchUntilStorageRecovers(t *testing.T) {
	c := &clock{now: t0}
	dir := filepath.Join(t.TempDir(), "state")
	path := filepath.Join(dir, "figures.json")
	b := restarted(t, path, c)
	require.NoError(t, b.Report("sub", reported(80, 40)))
	c.add(time.Hour)
	rule := core.BudgetRule{}
	require.True(t, b.Headroom("sub", rule))
	require.False(t, b.Admit("sub", rule).Allowed)
	require.True(t, b.Status("sub").Bootstrap.IsZero())
	require.NoError(t, os.Mkdir(dir, 0700))
	require.True(t, b.Admit("sub", rule).Bootstrap)
	require.False(t, restarted(t, path, c).Admit("sub", rule).Allowed)
}

func TestStaleReportedWindowKeepsItsReset(t *testing.T) {
	c := &clock{now: t0}
	path := filepath.Join(t.TempDir(), "figures.json")
	b := restarted(t, path, c)
	short, long := t0.Add(time.Hour), t0.Add(48*time.Hour)
	f := Figure{FiveHour: Window{Left: 0, Resets: short}, Week: Window{Left: 10, Resets: long}}
	require.NoError(t, b.Report("sub", Report{Figure: &f, Called: true}))
	c.now = short.Add(-time.Second)
	b = restarted(t, path, c)
	both := core.BudgetRule{Floor: 10}
	zero := core.BudgetRule{}
	week := core.BudgetRule{Windows: []string{core.WindowWeek}}
	require.Equal(t, Unknown, b.Status("sub").State)
	require.False(t, b.Headroom("sub", zero))
	require.False(t, b.Admit("sub", both).Allowed)
	require.True(t, b.Headroom("sub", week), "a rule ignoring the spent window can still probe")
	require.True(t, b.Status("sub").Bootstrap.IsZero())
	c.now = short
	require.False(t, b.Admit("sub", both).Allowed, "the week is still at its floor")
	require.True(t, b.Admit("sub", zero).Bootstrap)
	require.False(t, b.Headroom("sub", zero))
	c.now = long.Add(-time.Second)
	require.False(t, b.Headroom("sub", both))
	c.now = long
	require.True(t, b.Admit("sub", both).Bootstrap)
	require.False(t, b.Admit("sub", both).Allowed)
}

func TestFreshReportSupersedesAStaleReset(t *testing.T) {
	c := &clock{now: t0}
	b, _ := reportedBook(t, "", c)
	f := fig(80, 0)
	f.FiveHour.Resets = t0.Add(4 * time.Hour)
	require.NoError(t, b.Report("sub", Report{Figure: &f, Called: true}))
	c.add(time.Hour)
	require.False(t, b.Admit("sub", core.BudgetRule{}).Allowed)
	require.NoError(t, b.Report("sub", reported(70, 50)))
	require.Equal(t, core.BudgetAdmission{Allowed: true}, b.Admit("sub", core.BudgetRule{}))
}

func TestWeeklyMeterSurvivesNoLimitsFault(t *testing.T) {
	a := metered("work")
	a.Reader = "codex-subscription-weekly"
	a.WorkspaceID = "fixture"
	path := filepath.Join(t.TempDir(), "figures")
	open := func() *Book {
		return New([]config.Account{a}, func(config.Account) (Reader, error) { return nil, ErrReported }, WithFigures(path))
	}
	b := open()
	// Workspace accounts reject status-line reports. Exercise the fault
	// transition directly so a future no-limits signal also keeps the meter.
	require.ErrorIs(t, b.Report(a.Name, Report{Called: true}), errNotReported)
	b.reportNoLimits(a.Name)
	require.Equal(t, Fault, b.Status(a.Name).State)
	require.True(t, b.Status(a.Name).WeeklyOnly)
	b.ReportWorkspace(a.Name, a.WorkspaceID, Figure{Week: Window{Left: 60}}, time.Now())
	for _, book := range []*Book{b, open()} {
		s := book.Status(a.Name)
		require.True(t, s.WeeklyOnly)
		require.Equal(t, Readable, s.State)
		require.Equal(t, 60.0, s.Figure.Week.Left)
		require.True(t, book.Headroom(a.Name, core.BudgetRule{}))
		require.False(t, book.Headroom(a.Name, core.BudgetRule{Windows: []string{core.WindowFiveHour}}))
	}
}

func TestWorkspaceLimitOrdering(t *testing.T) {
	a := metered("work")
	a.WorkspaceID = "one"
	now := t0
	file := filepath.Join(t.TempDir(), "figures")
	open := func() *Book {
		return New([]config.Account{a}, func(config.Account) (Reader, error) { return nil, ErrReported }, WithClock(func() time.Time { return now }), WithMaxStale(time.Hour), WithFigures(file))
	}
	book := open()
	book.ReportWorkspace(a.Name, a.WorkspaceID, fig(60, 70), now)
	// Newer than the last reading, but already stale when delivered.
	now = t0.Add(2 * time.Hour)
	book.ReportWorkspaceLimit(a.Name, a.WorkspaceID, t0.Add(time.Minute))
	require.Zero(t, open().Status(a.Name).limitedAt)
	book.ReportWorkspaceLimit(a.Name, a.WorkspaceID, now)
	book.ReportWorkspace(a.Name, a.WorkspaceID, fig(90, 90), now)
	require.Contains(t, book.Status(a.Name).Unknown, "usage limit")
	require.False(t, open().Admit(a.Name, core.BudgetRule{}).Allowed)
	// Switching the reader discards the old windows, but retains the hold.
	a.Reader = "codex-subscription-weekly"
	weekly := open()
	require.True(t, weekly.Status(a.Name).WeeklyOnly)
	require.Contains(t, weekly.Status(a.Name).Unknown, "usage limit")
	require.False(t, weekly.Admit(a.Name, core.BudgetRule{}).Allowed)

	// Exercise restoration independently of which fields the current writer clears.
	saved := keptFigure{WorkspaceID: a.WorkspaceID, WeeklyOnly: true, LimitedAt: now, UnsupportedAt: now.Add(-time.Minute)}
	raw, err := json.Marshal(map[string]keptFigure{a.Name: saved})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(file, raw, 0600))
	require.Contains(t, open().Status(a.Name).Unknown, "usage limit")
}

var t0 = time.Date(2026, 12, 18, 18, 0, 0, 0, time.UTC)
