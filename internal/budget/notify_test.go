package budget

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// rechecking is a book with the default rechecks and a five-minute poll.
func rechecking(t *testing.T, r Reader) (*Book, *notices, *clock) {
	t.Helper()
	c := &clock{now: time.Date(2026, 12, 4, 14, 0, 0, 0, time.UTC)}
	n := &notices{}
	b := New([]config.Account{metered("sub")}, func(config.Account) (Reader, error) { return r, nil },
		WithClock(c.Now), WithMaxStale(15*time.Minute),
		WithNotices(func(s Status) { n.faults = append(n.faults, s.Account+": "+s.Fault) }, func(s Status) { n.clears = append(n.clears, s.Account) }))
	b.every = 5 * time.Minute
	return b, n, c
}

// pollEvery polls every step until the reader has been read reads more times,
// and returns the time between each of those reads.
func pollEvery(ctx context.Context, b *Book, c *clock, r *countingReader, step time.Duration, reads int) []time.Duration {
	var waits []time.Duration
	last := c.Now()
	for len(waits) < reads {
		c.add(step)
		before := r.reads
		b.Poll(ctx)
		if r.reads > before {
			waits = append(waits, c.Now().Sub(last))
			last = c.Now()
		}
	}
	return waits
}

func TestTheDefaultsAreAOneMinuteRecheckAndFiveFailedReads(t *testing.T) {
	b := New(nil, nil, WithRecheck(0), WithNotifyAfter(0))
	assert.Equal(t, time.Minute, b.recheck)
	assert.Equal(t, 5, b.notifyAfter)
	b = New(nil, nil, WithRecheck(time.Second), WithNotifyAfter(2))
	assert.Equal(t, time.Second, b.recheck)
	assert.Equal(t, 2, b.notifyAfter)
}

func TestARefusalThatClearsWithinTheRechecksIsToldToNoOne(t *testing.T) {
	r := &countingReader{fakeReader: fakeReader{f: fig(80, 60)}}
	b, n, c := rechecking(t, r)
	ctx := context.Background()
	b.Poll(ctx)
	r.set(Figure{}, errors.New("usage endpoint refused the login's token (HTTP 401)"))
	c.add(5 * time.Minute)
	b.Poll(ctx)
	assert.Equal(t, Fault, b.Status("sub").State, "the account is at fault at once: no headroom")
	assert.False(t, b.Headroom("sub", core.BudgetRule{}))

	assert.Equal(t, []time.Duration{time.Minute, time.Minute, time.Minute}, pollEvery(ctx, b, c, r, 30*time.Second, 3), "read again each minute")
	r.set(fig(70, 50), nil)
	assert.Equal(t, []time.Duration{time.Minute}, pollEvery(ctx, b, c, r, 30*time.Second, 1))
	assert.Equal(t, Readable, b.Status("sub").State)
	assert.Empty(t, n.faults, "four failed reads in a row are logged, not told")
	assert.Empty(t, n.clears, "and there is nothing told to clear")

	assert.Equal(t, 5*time.Minute, b.wait(), "a good read goes back to the poll interval")
	r.set(Figure{}, errors.New("refused again"))
	pollEvery(ctx, b, c, r, 30*time.Second, 4)
	assert.Empty(t, n.faults, "a good read starts the count over")
}

func TestAFaultIsToldOnceAtTheFifthFailedReadInARow(t *testing.T) {
	r := &countingReader{fakeReader: fakeReader{f: fig(80, 60)}}
	b, n, c := rechecking(t, r)
	ctx := context.Background()
	b.Poll(ctx)
	r.set(Figure{}, errors.New("usage endpoint refused the login's token (HTTP 401)"))
	c.add(5 * time.Minute)
	b.Poll(ctx)
	pollEvery(ctx, b, c, r, 30*time.Second, 3)
	require.Empty(t, n.faults, "four")
	pollEvery(ctx, b, c, r, 30*time.Second, 1)
	assert.Equal(t, []string{"sub: usage endpoint refused the login's token (HTTP 401)"}, n.faults, "the fifth is told")

	assert.Equal(t, 5*time.Minute, b.wait(), "once told, read at the poll interval")
	pollEvery(ctx, b, c, r, 5*time.Minute, 2)
	assert.Len(t, n.faults, 1, "and told once, not every read")

	r.set(fig(70, 50), nil)
	pollEvery(ctx, b, c, r, 30*time.Second, 1)
	assert.Equal(t, []string{"sub"}, n.clears, "the end of a told fault is told")

	r.set(Figure{}, errors.New("refused again"))
	pollEvery(ctx, b, c, r, 30*time.Second, 5)
	assert.Len(t, n.faults, 2, "a new fault that lasts is told again")
}

func TestAFirstReadThatKeepsFailingIsToldAtTheFifth(t *testing.T) {
	r := &countingReader{fakeReader: fakeReader{err: errors.New("refused")}}
	b, n, c := rechecking(t, r)
	ctx := context.Background()
	b.Poll(ctx)
	pollEvery(ctx, b, c, r, time.Minute, 3)
	assert.Empty(t, n.faults)
	pollEvery(ctx, b, c, r, time.Minute, 1)
	assert.Equal(t, []string{"sub: refused"}, n.faults)
}

func TestATransientFailureIsRecheckedNoSoonerThanAskedThenBacksOffFromThePoll(t *testing.T) {
	r := &countingReader{fakeReader: fakeReader{f: fig(80, 60)}}
	b, n, c := rechecking(t, r)
	b.maxStale = 24 * time.Hour
	ctx := context.Background()
	b.Poll(ctx)
	r.set(Figure{}, &TransientError{Err: errors.New("429")})
	c.add(time.Minute)
	b.Poll(ctx)
	r.set(Figure{}, &TransientError{Err: errors.New("429"), RetryAfter: 2 * time.Minute})
	// The first wait follows the plain 429; each later one the 2m asked.
	assert.Equal(t, []time.Duration{time.Minute, 2 * time.Minute, 2 * time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute},
		pollEvery(ctx, b, c, r, 30*time.Second, 6), "rechecks until the fifth failure, then the back-off from the poll interval")
	assert.Equal(t, Readable, b.Status("sub").State, "the kept figure is still within its limit")
	assert.Empty(t, n.faults, "and a kept figure is no fault to tell")
}

func TestAKeptFigurePastItsLimitIsToldHoweverFewReadsWereTried(t *testing.T) {
	r := &countingReader{fakeReader: fakeReader{f: fig(80, 60)}}
	b, n, c := rechecking(t, r)
	ctx := context.Background()
	b.Poll(ctx)
	r.set(Figure{}, &TransientError{Err: errors.New("usage endpoint answered HTTP 503"), RetryAfter: time.Hour})
	c.add(time.Minute)
	b.Poll(ctx)
	c.add(15 * time.Minute)
	b.Poll(ctx)
	assert.Equal(t, 2, r.reads, "one failed read")
	assert.Len(t, n.faults, 1, "reads have failed for the whole limit")
	b.Poll(ctx)
	assert.Len(t, n.faults, 1, "once")

	r.set(fig(70, 50), nil)
	c.add(time.Hour)
	b.Poll(ctx)
	assert.Equal(t, []string{"sub"}, n.clears)
}

func TestRunWakesForARecheckSoonerThanThePoll(t *testing.T) {
	r := &countingReader{fakeReader: fakeReader{f: fig(80, 60)}}
	b, _, c := rechecking(t, r)
	assert.Equal(t, 5*time.Minute, b.wait(), "nothing to recheck")
	b.Poll(context.Background())
	r.set(Figure{}, errors.New("refused"))
	b.Poll(context.Background())
	assert.Equal(t, time.Minute, b.wait())
	c.add(40 * time.Second)
	assert.Equal(t, 20*time.Second, b.wait())
	c.add(time.Minute)
	assert.Equal(t, time.Millisecond, b.wait(), "an overdue recheck is not a busy loop")
}
