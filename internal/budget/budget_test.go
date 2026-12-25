package budget

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

type fakeReader struct {
	mu  sync.Mutex
	f   Figure
	err error
}

func (r *fakeReader) set(f Figure, err error) { r.mu.Lock(); r.f, r.err = f, err; r.mu.Unlock() }
func (r *fakeReader) Read(context.Context) (Figure, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.f, r.err
}

func fig(week, five float64) Figure {
	return Figure{Week: Window{Left: week}, FiveHour: Window{Left: five}}
}

type notices struct{ faults, clears []string }

func book(t *testing.T, readers map[string]*fakeReader, accounts ...config.Account) (*Book, *notices) {
	t.Helper()
	n := &notices{}
	b := New(accounts, func(a config.Account) (Reader, error) {
		if r, ok := readers[a.Name]; ok {
			return r, nil
		}
		return nil, errors.New("no reader for " + a.Name)
	}, WithNotifyAfter(1), // told at the first failed read: the rechecks are notify_test.go's
		WithNotices(func(s Status) { n.faults = append(n.faults, s.Account+": "+s.Fault) }, func(s Status) { n.clears = append(n.clears, s.Account) }))
	return b, n
}

func metered(name string) config.Account {
	yes := true
	return config.Account{Name: name, Metered: &yes, Reader: "fake"}
}

func unmetered(name string) config.Account {
	no := false
	return config.Account{Name: name, Metered: &no}
}

func TestAnUnmeteredAccountAlwaysHasHeadroomAndIsNeverRead(t *testing.T) {
	b, _ := book(t, nil, unmetered("local"))
	b.Poll(context.Background())
	assert.Equal(t, Unmetered, b.Status("local").State)
	assert.True(t, b.Headroom("local", core.BudgetRule{Floor: 99}))
}

func TestAMeteredAccountIsAtFaultUntilItsFirstRead(t *testing.T) {
	r := &fakeReader{f: fig(50, 50)}
	b, n := book(t, map[string]*fakeReader{"sub": r}, metered("sub"))
	assert.Equal(t, Fault, b.Status("sub").State)
	assert.Equal(t, "not read yet", b.Status("sub").Fault)
	assert.True(t, b.Headroom("sub", core.BudgetRule{}))
	b.Poll(context.Background())
	assert.Equal(t, Readable, b.Status("sub").State)
	assert.True(t, b.Headroom("sub", core.BudgetRule{}))
	assert.Empty(t, n.faults, "a first read that succeeds tells no one")
	assert.Empty(t, n.clears, "and clears nothing anyone was told of")
}

func TestAFailedReadIsAFaultToldOnceAndClearedByTheNextGoodRead(t *testing.T) {
	r := &fakeReader{f: fig(50, 50)}
	b, n := book(t, map[string]*fakeReader{"sub": r}, metered("sub"))
	ctx := context.Background()
	b.Poll(ctx)
	r.set(Figure{}, errors.New("endpoint down"))
	b.Poll(ctx)
	b.Poll(ctx)
	s := b.Status("sub")
	assert.Equal(t, Fault, s.State)
	assert.Equal(t, "endpoint down", s.Fault)
	assert.True(t, b.Headroom("sub", core.BudgetRule{}))
	assert.Equal(t, []string{"sub: endpoint down"}, n.faults, "told once, not every poll")
	assert.Equal(t, fig(50, 50), s.Figure, "the last measurement survives the fault")

	r.set(fig(40, 30), nil)
	b.Poll(ctx)
	assert.Equal(t, Readable, b.Status("sub").State)
	assert.Equal(t, []string{"sub"}, n.clears)
}

func TestAFirstReadThatFailsIsTold(t *testing.T) {
	r := &fakeReader{err: errors.New("refused")}
	b, n := book(t, map[string]*fakeReader{"sub": r}, metered("sub"))
	b.Poll(context.Background())
	assert.Equal(t, []string{"sub: refused"}, n.faults)
}

func TestAnAccountWhoseReaderCannotBeBuiltIsAtFaultAndToldWhenRun(t *testing.T) {
	b, n := book(t, nil, metered("sub"))
	assert.Equal(t, "no reader for sub", b.Status("sub").Fault)
	assert.Equal(t, core.BudgetAdmission{Allowed: true}, b.Admit("sub", core.BudgetRule{}))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	b.Run(ctx, time.Hour)
	assert.Equal(t, []string{"sub: no reader for sub"}, n.faults)
}

func TestNoAccountAndAnUnknownAccountAreFaultsNeverUnmetered(t *testing.T) {
	b, _ := book(t, nil, unmetered("local"))
	for _, name := range []string{"", "elsewhere"} {
		s := b.Status(name)
		assert.Equal(t, Fault, s.State, "%q", name)
		assert.False(t, b.Headroom(name, core.BudgetRule{}), "%q", name)
	}
	assert.Contains(t, b.Status("").Fault, "names no account")
	assert.Contains(t, b.Status("elsewhere").Fault, `"elsewhere" is not configured`)
}

func TestHeadroomIsJudgedByTheAgentsOwnRule(t *testing.T) {
	r := &fakeReader{f: fig(80, 10)}
	b, _ := book(t, map[string]*fakeReader{"sub": r}, metered("sub"))
	b.Poll(context.Background())
	for name, c := range map[string]struct {
		rule core.BudgetRule
		want bool
	}{
		"every window above 0":         {core.BudgetRule{}, true},
		"both windows above 20":        {core.BudgetRule{Floor: 20}, false},
		"the week alone above 20":      {core.BudgetRule{Windows: []string{core.WindowWeek}, Floor: 20}, true},
		"the five-hour alone above 20": {core.BudgetRule{Windows: []string{core.WindowFiveHour}, Floor: 20}, false},
		"at the floor is not above it": {core.BudgetRule{Windows: []string{core.WindowFiveHour}, Floor: 10}, false},
		"just under the floor":         {core.BudgetRule{Windows: []string{core.WindowFiveHour}, Floor: 9.9}, true},
		"the week alone above 80":      {core.BudgetRule{Windows: []string{core.WindowWeek}, Floor: 80}, false},
	} {
		assert.Equal(t, c.want, b.Headroom("sub", c.rule), name)
	}
	r.set(fig(0, 50), nil)
	b.Poll(context.Background())
	assert.False(t, b.Headroom("sub", core.BudgetRule{}), "a spent week is no headroom")
	assert.True(t, b.Headroom("sub", core.BudgetRule{Windows: []string{core.WindowFiveHour}}), "unless the rule weighs only the five hours")
}

func TestAllListsEveryAccountByName(t *testing.T) {
	b, _ := book(t, nil, unmetered("b"), metered("a"))
	var names []string
	for _, s := range b.All() {
		names = append(names, s.Account)
	}
	assert.Equal(t, "a,b", strings.Join(names, ","))
}

func TestReaderFaultDoesNotEraseMeasuredLimit(t *testing.T) {
	r := &fakeReader{f: fig(0, 80)}
	b, _ := book(t, map[string]*fakeReader{"sub": r}, metered("sub"))
	b.Poll(context.Background())
	r.set(Figure{}, errors.New("reader unavailable"))
	b.Poll(context.Background())
	assert.False(t, b.Admit("sub", core.BudgetRule{}).Allowed)
	assert.True(t, b.Headroom("sub", core.BudgetRule{Windows: []string{core.WindowFiveHour}}))
}
