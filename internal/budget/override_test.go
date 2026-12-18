package budget

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

var t0 = time.Date(2026, 12, 18, 18, 0, 0, 0, time.UTC)

func overrideBook(t *testing.T, file string, c *clock, readers map[string]*fakeReader, accounts ...config.Account) *Book {
	t.Helper()
	return New(accounts, func(a config.Account) (Reader, error) {
		if r, ok := readers[a.Name]; ok {
			return r, nil
		}
		return nil, errors.New("no reader for " + a.Name)
	}, WithClock(c.Now), WithOverrides(file))
}

// The override stands in for an unreadable figure and for nothing else
// (ADR-0108 points 1 and 4): a readable figure gates, override or not.
func TestAnOverrideGivesHeadroomOnlyWhileTheFigureCannotBeRead(t *testing.T) {
	c := &clock{now: t0}
	r := &fakeReader{err: errors.New("usage endpoint answered HTTP 429")}
	b := overrideBook(t, "", c, map[string]*fakeReader{"sub": r}, metered("sub"))
	b.Poll(context.Background())
	require.Equal(t, Fault, b.Status("sub").State)
	assert.False(t, b.Headroom("sub", core.BudgetRule{}), "at fault, no headroom by default")
	_, overriding := b.Overriding("sub")
	assert.False(t, overriding)

	o, err := b.SetOverride("sub", t0.Add(time.Hour))
	require.NoError(t, err)
	assert.Equal(t, Override{SetAt: t0, Until: t0.Add(time.Hour)}, o)
	assert.True(t, b.Headroom("sub", core.BudgetRule{Floor: 99}), "at fault under an override: headroom, whatever the rule")
	until, overriding := b.Overriding("sub")
	assert.True(t, overriding)
	assert.Equal(t, t0.Add(time.Hour), until)
	s := b.Status("sub")
	assert.Equal(t, Fault, s.State, "the reader's own status still shows")
	assert.Equal(t, "usage endpoint answered HTTP 429", s.Fault)
	assert.Equal(t, &o, s.Override)

	// The meter recovers inside the window: its figure gates.
	r.set(fig(0, 40), nil)
	c.add(time.Minute)
	b.Poll(context.Background())
	assert.Equal(t, Readable, b.Status("sub").State)
	assert.False(t, b.Headroom("sub", core.BudgetRule{}), "a readable exhausted figure holds work inside the window")
	assert.True(t, b.Headroom("sub", core.BudgetRule{Windows: []string{core.WindowFiveHour}}), "a readable figure is judged by the rule as ever")
	assert.False(t, b.Headroom("sub", core.BudgetRule{Windows: []string{core.WindowFiveHour}, Floor: 40}))
	_, overriding = b.Overriding("sub")
	assert.False(t, overriding, "headroom from a real read is not the override's")
	assert.NotNil(t, b.Status("sub").Override, "the override still holds until it ends")

	// It fails again: the override stands in again.
	r.set(Figure{}, errors.New("usage endpoint refused the login's token (HTTP 401)"))
	c.add(time.Minute)
	b.Poll(context.Background())
	assert.True(t, b.Headroom("sub", core.BudgetRule{}))
}

// A kept figure that has grown past the stale limit is a fault: the override
// stands in for it from that moment.
func TestAnOverrideStandsInForAStaleKeptFigure(t *testing.T) {
	c := &clock{now: t0}
	r := &fakeReader{f: fig(0, 0)}
	b := New([]config.Account{metered("sub")}, func(config.Account) (Reader, error) { return r, nil }, WithClock(c.Now), WithMaxStale(10*time.Minute))
	b.Poll(context.Background())
	_, err := b.SetOverride("sub", t0.Add(time.Hour))
	require.NoError(t, err)
	r.set(Figure{}, &TransientError{Err: errors.New("usage endpoint answered HTTP 429")})
	c.add(time.Minute)
	b.Poll(context.Background())
	assert.False(t, b.Headroom("sub", core.BudgetRule{}), "the kept figure, exhausted, still gates")
	c.add(10 * time.Minute)
	assert.Equal(t, Fault, b.Status("sub").State)
	assert.True(t, b.Headroom("sub", core.BudgetRule{}))
}

// The override is bounded in time and ends by itself, or when cleared
// (ADR-0108 point 2).
func TestAnOverrideEndsAtItsTimeOrWhenCleared(t *testing.T) {
	c := &clock{now: t0}
	b := overrideBook(t, "", c, nil, metered("sub"), metered("work"))
	_, err := b.SetOverride("sub", t0.Add(time.Hour))
	require.NoError(t, err)
	_, err = b.SetOverride("work", t0.Add(time.Hour))
	require.NoError(t, err)

	c.add(time.Hour - time.Second)
	assert.True(t, b.Headroom("sub", core.BudgetRule{}))
	c.add(time.Second)
	assert.Nil(t, b.Status("sub").Override, "at its time it shows no longer, before anything ends it")
	assert.False(t, b.Headroom("sub", core.BudgetRule{}), "at its time it has ended")
	assert.Nil(t, b.Status("sub").Override)
	assert.ErrorIs(t, b.ClearOverride("sub"), ErrNoOverride, "an ended override is gone")

	c.add(-time.Hour)
	_, err = b.SetOverride("work", t0.Add(2*time.Hour))
	require.NoError(t, err, "setting again replaces it")
	assert.Equal(t, t0.Add(2*time.Hour), b.Status("work").Override.Until)
	require.NoError(t, b.ClearOverride("work"))
	assert.False(t, b.Headroom("work", core.BudgetRule{}))
	assert.Nil(t, b.Status("work").Override)
	assert.ErrorIs(t, b.ClearOverride("work"), ErrNoOverride)
}

// Only a configured, metered account takes an override, and only one that
// ends after now (ADR-0108 points 1 and 2).
func TestAnOverrideIsOnlyForAConfiguredMeteredAccount(t *testing.T) {
	c := &clock{now: t0}
	b := overrideBook(t, "", c, nil, metered("sub"), unmetered("local"))
	for account, want := range map[string]string{
		"local": `account "local" is unmetered`,
		"gone":  `account "gone" is not configured`,
		"":      `account "" is not configured`,
	} {
		_, err := b.SetOverride(account, t0.Add(time.Hour))
		assert.ErrorContains(t, err, want, account)
	}
	assert.False(t, b.Headroom("", core.BudgetRule{}), "an agent naming no account never gains headroom")
	assert.False(t, b.Headroom("gone", core.BudgetRule{}))
	for _, until := range []time.Time{t0, t0.Add(-time.Minute)} {
		_, err := b.SetOverride("sub", until)
		assert.ErrorContains(t, err, "must end after now", until.String())
	}
	assert.Nil(t, b.Status("sub").Override)
	// A metered account whose reader could not be built is at fault for good:
	// it is the one the override is most for.
	_, err := b.SetOverride("sub", t0.Add(time.Hour))
	require.NoError(t, err)
	assert.True(t, b.Headroom("sub", core.BudgetRule{}))
}

// The override and its clock survive a restart; one whose time ran out while
// the node was down, or whose account is no longer metered, does not
// (ADR-0108 point 2).
func TestAnOverrideIsKeptAcrossARestart(t *testing.T) {
	file := filepath.Join(t.TempDir(), "budget-overrides.json")
	c := &clock{now: t0}
	b := overrideBook(t, file, c, nil, metered("sub"), metered("work"), metered("old"))
	_, err := b.SetOverride("sub", t0.Add(time.Hour))
	require.NoError(t, err)
	_, err = b.SetOverride("work", t0.Add(10*time.Minute))
	require.NoError(t, err)
	_, err = b.SetOverride("old", t0.Add(time.Hour))
	require.NoError(t, err)
	info, err := os.Stat(file)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	c.add(20 * time.Minute)
	again := overrideBook(t, file, c, nil, metered("sub"), metered("work"), unmetered("old"))
	assert.Equal(t, &Override{SetAt: t0, Until: t0.Add(time.Hour)}, again.Status("sub").Override, "kept, with its own clock")
	assert.True(t, again.Headroom("sub", core.BudgetRule{}))
	assert.Nil(t, again.Status("work").Override, "its time ran out while the node was down")
	assert.False(t, again.Headroom("work", core.BudgetRule{}))
	assert.Nil(t, again.Status("old").Override)

	third := overrideBook(t, file, c, nil, metered("sub"), metered("work"), metered("old"))
	assert.Nil(t, third.Status("old").Override, "an override dropped at a start is gone from the file")
	require.NoError(t, third.ClearOverride("sub"))
	assert.Nil(t, overrideBook(t, file, c, nil, metered("sub")).Status("sub").Override, "a clear is kept too")
}

// A file of overrides that cannot be read leaves none: an unreadable figure
// then blocks, as by default.
func TestAnUnreadableOverrideFileLeavesNone(t *testing.T) {
	file := filepath.Join(t.TempDir(), "budget-overrides.json")
	require.NoError(t, os.WriteFile(file, []byte("{not json"), 0o600))
	c := &clock{now: t0}
	b := overrideBook(t, file, c, nil, metered("sub"))
	assert.Nil(t, b.Status("sub").Override)
	assert.False(t, b.Headroom("sub", core.BudgetRule{}))
}

// An override that cannot be kept is not placed: one the node would forget at
// its next start would end early without anyone saying so.
func TestAnOverrideThatCannotBeKeptIsNotPlaced(t *testing.T) {
	c := &clock{now: t0}
	b := overrideBook(t, filepath.Join(t.TempDir(), "missing-dir", "budget-overrides.json"), c, nil, metered("sub"))
	_, err := b.SetOverride("sub", t0.Add(time.Hour))
	assert.ErrorContains(t, err, "could not be kept")
	assert.Nil(t, b.Status("sub").Override)
	assert.False(t, b.Headroom("sub", core.BudgetRule{}))
}
