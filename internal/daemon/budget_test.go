package daemon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend/builtin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/budget"
	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/compact"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mirror"
)

type switchReader struct {
	mu  sync.Mutex
	err error
}

func (r *switchReader) fail(err error) { r.mu.Lock(); r.err = err; r.mu.Unlock() }
func (r *switchReader) Read(context.Context) (budget.Figure, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return budget.Figure{}, r.err
	}
	return budget.Figure{Week: budget.Window{Left: 93}, FiveHour: budget.Window{Left: 54}}, nil
}

func budgetOf(t *testing.T, n *node, account string) local.BudgetJSON {
	t.Helper()
	all, err := n.client.Budget(context.Background())
	require.NoError(t, err)
	for _, b := range all {
		if b.Account == account {
			return b
		}
	}
	t.Fatalf("no account %q in %v", account, all)
	return local.BudgetJSON{}
}

func TestTheNodeReadsItsAccountsAndTellsTheOperatorOfAFault(t *testing.T) {
	yes, no := true, false
	r := &switchReader{}
	n := startNodeWith(t, map[string]string{"a": ""}, func(_, _ string, cfg *config.Config) {
		cfg.Orchestrator.Accounts = []config.Account{
			{Name: "sub", Metered: &yes, Reader: "claude-subscription", Credentials: "/unused"},
			{Name: "local", Metered: &no},
		}
		cfg.Orchestrator.Budget.Poll = 20 * time.Millisecond
	}, func(o *Options) {
		o.BudgetReader = func(a config.Account) (budget.Reader, error) {
			require.Equal(t, "sub", a.Name, "an unmetered account is never given a reader")
			return r, nil
		}
	})

	assert.Equal(t, local.BudgetJSON{Account: "local", State: "unmetered", Since: budgetOf(t, n, "local").Since, Headroom: true}, budgetOf(t, n, "local"))
	require.Eventually(t, func() bool { return budgetOf(t, n, "sub").State == "readable" }, 5*time.Second, 10*time.Millisecond)
	sub := budgetOf(t, n, "sub")
	require.NotNil(t, sub.Week)
	assert.InDelta(t, 93, sub.Week.Left, 1e-9)
	assert.InDelta(t, 54, sub.FiveHour.Left, 1e-9)
	assert.True(t, sub.Headroom)

	r.fail(errors.New("usage endpoint answered HTTP 500"))
	got := n.next(t)
	assert.Equal(t, "pao", got.Sender)
	assert.Contains(t, got.Text, `account "sub" cannot be read (usage endpoint answered HTTP 500)`)
	assert.Contains(t, got.Text, "running work is not stopped")
	sub = budgetOf(t, n, "sub")
	assert.Equal(t, "fault", sub.State)
	assert.False(t, sub.Headroom)
	assert.Nil(t, sub.Week, "a fault shows no figure")

	r.fail(nil)
	got = n.next(t)
	assert.True(t, strings.HasPrefix(got.Text, `budget: account "sub" reads again`), got.Text)
	assert.Equal(t, "readable", budgetOf(t, n, "sub").State)
}

func TestAnAccountWithNoReaderInThisBuildIsAFaultAtStart(t *testing.T) {
	yes := true
	n := startNodeWith(t, map[string]string{"a": ""}, func(_, _ string, cfg *config.Config) {
		cfg.Orchestrator.Accounts = []config.Account{{Name: "sub", Metered: &yes, Reader: "elsewhere"}}
	})
	sub := budgetOf(t, n, "sub")
	assert.Equal(t, "fault", sub.State)
	assert.Equal(t, `no reader "elsewhere" in this build`, sub.Fault)
	assert.False(t, sub.Headroom)
}

// The operator's budget override (ADR-0108) is placed and cleared on the
// local channel, shows beside the reader's own status, and is kept across a
// restart.
func TestTheOperatorOverridesTheBudgetOfAnAccountThatCannotBeRead(t *testing.T) {
	yes, no := true, false
	var state string
	n := startNodeWith(t, map[string]string{"a": ""}, func(_, _ string, cfg *config.Config) {
		cfg.Orchestrator.Accounts = []config.Account{{Name: "sub", Metered: &yes, Reader: "elsewhere"}, {Name: "local", Metered: &no}}
		cfg.Orchestrator.Budget.OverrideFor = 2 * time.Hour
		state = cfg.Orchestrator.StateDir
	})
	ctx := context.Background()
	before := time.Now()
	o, err := n.client.SetBudgetOverride(ctx, "sub", 0)
	require.NoError(t, err)
	assert.WithinDuration(t, before.Add(2*time.Hour), o.Until, time.Minute, "the configured default")
	sub := budgetOf(t, n, "sub")
	assert.Equal(t, "fault", sub.State, "the reader's own status shows")
	assert.Equal(t, `no reader "elsewhere" in this build`, sub.Fault)
	assert.True(t, sub.Headroom)
	require.NotNil(t, sub.Override)
	assert.True(t, o.Until.Equal(sub.Override.Until))
	raw, err := os.ReadFile(filepath.Join(state, budgetOverridesFile))
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"sub"`, "kept for a restart")

	o, err = n.client.SetBudgetOverride(ctx, "sub", 30*time.Minute)
	require.NoError(t, err)
	assert.WithinDuration(t, time.Now().Add(30*time.Minute), o.Until, time.Minute, "the operator's own time")

	_, err = n.client.SetBudgetOverride(ctx, "local", 0)
	assert.ErrorContains(t, err, `400: account "local" is unmetered`)
	_, err = n.client.SetBudgetOverride(ctx, "gone", 0)
	assert.ErrorContains(t, err, `400: account "gone" is not configured`)

	require.NoError(t, n.client.ClearBudgetOverride(ctx, "sub"))
	sub = budgetOf(t, n, "sub")
	assert.False(t, sub.Headroom)
	assert.Nil(t, sub.Override)
	assert.ErrorContains(t, n.client.ClearBudgetOverride(ctx, "sub"), `404: the account has no budget override: "sub"`)
}

func TestABudgetOverrideNeedsAPositiveTime(t *testing.T) {
	yes := true
	n := startNodeWith(t, map[string]string{"a": ""}, func(_, _ string, cfg *config.Config) {
		cfg.Orchestrator.Accounts = []config.Account{{Name: "sub", Metered: &yes, Reader: "elsewhere"}}
	})
	_, err := n.client.SetBudgetOverride(context.Background(), "sub", -time.Hour)
	assert.ErrorContains(t, err, "400: for must be a positive duration")
	assert.Nil(t, budgetOf(t, n, "sub").Override)
}

// Told of a fault while an override holds, the operator is told work still
// runs, not that it stops.
func TestAFaultUnderAnOverrideIsToldAsOne(t *testing.T) {
	yes := true
	cfg := &config.Config{}
	cfg.Orchestrator.StateDir = t.TempDir()
	cfg.Orchestrator.Accounts = []config.Account{{Name: "sub", Metered: &yes, Reader: "elsewhere"}}
	require.NoError(t, os.WriteFile(filepath.Join(cfg.Orchestrator.StateDir, budgetOverridesFile),
		[]byte(`{"sub":{"set_at":"2026-12-18T18:00:00Z","until":"2999-01-01T00:00:00Z"}}`), 0o600))
	inbox := operatorInbox{got: make(chan core.Message, 4)}
	book := newBudget(context.Background(), cfg, inbox, nil)
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	book.Run(ended, time.Hour)
	require.Len(t, inbox.got, 1)
	m := <-inbox.got
	assert.Contains(t, m.Text, `account "sub" cannot be read (no reader "elsewhere" in this build). Your budget override holds until 2999-01-01T00:00:00Z, so work is still dispatched to its agents without a budget read.`)
}

type operatorInbox struct{ got chan core.Message }

func (o operatorInbox) NotifyOperators(_ context.Context, m core.Message) (core.Message, error) {
	o.got <- m
	return m, nil
}

// The tell at start is sent before any local stream can be open, so it is
// checked here at the notifier rather than on a stream.
func TestAnAccountWithNoReaderInThisBuildIsToldToTheOperatorAtStart(t *testing.T) {
	yes := true
	cfg := &config.Config{}
	cfg.Orchestrator.Accounts = []config.Account{{Name: "sub", Metered: &yes, Reader: "elsewhere"}}
	inbox := operatorInbox{got: make(chan core.Message, 4)}
	book := newBudget(context.Background(), cfg, inbox, nil)
	// Run tells first; ended already, it then returns rather than poll.
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	book.Run(ended, time.Hour)
	require.Len(t, inbox.got, 1)
	m := <-inbox.got
	assert.Equal(t, "pao", m.Sender)
	assert.Contains(t, m.Text, `account "sub" cannot be read (no reader "elsewhere" in this build)`)
	assert.Contains(t, m.Text, "running work is not stopped")
}

func TestARateLimitedReadKeepsTheFigureAndTellsNoOne(t *testing.T) {
	yes := true
	r := &switchReader{}
	n := startNodeWith(t, map[string]string{"a": ""}, func(_, _ string, cfg *config.Config) {
		cfg.Orchestrator.Accounts = []config.Account{{Name: "sub", Metered: &yes, Reader: "claude-subscription", Credentials: "/unused"}}
		cfg.Orchestrator.Budget = config.Budget{Poll: 20 * time.Millisecond, MaxStale: time.Hour}
	}, func(o *Options) { o.BudgetReader = func(config.Account) (budget.Reader, error) { return r, nil } })
	require.Eventually(t, func() bool { return budgetOf(t, n, "sub").State == "readable" }, 5*time.Second, 10*time.Millisecond)
	r.fail(&budget.TransientError{Err: errors.New("usage endpoint answered HTTP 429")})
	require.Eventually(t, func() bool { return budgetOf(t, n, "sub").Retrying != "" }, 5*time.Second, 10*time.Millisecond)
	sub := budgetOf(t, n, "sub")
	assert.Equal(t, "readable", sub.State)
	assert.True(t, sub.Headroom)
	assert.Equal(t, "usage endpoint answered HTTP 429", sub.Retrying)
	select {
	case m := <-n.events:
		t.Fatalf("no one is told of a failure that passes, got %q", m.Text)
	case <-time.After(200 * time.Millisecond):
	}
}

// flakyReader fails its first reads, then reads well.
type flakyReader struct {
	mu    sync.Mutex
	fails int
	reads int
}

func (r *flakyReader) Read(context.Context) (budget.Figure, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reads++
	if r.reads <= r.fails {
		return budget.Figure{}, errors.New("usage endpoint refused the login's token (HTTP 401)")
	}
	return budget.Figure{Week: budget.Window{Left: 93}, FiveHour: budget.Window{Left: 54}}, nil
}

func (r *flakyReader) count() int { r.mu.Lock(); defer r.mu.Unlock(); return r.reads }

func TestAReadThatFailsFourTimesThenReadsTellsNoOne(t *testing.T) {
	yes := true
	r := &flakyReader{fails: 4}
	n := startNodeWith(t, map[string]string{"a": ""}, func(_, _ string, cfg *config.Config) {
		cfg.Orchestrator.Accounts = []config.Account{{Name: "sub", Metered: &yes, Reader: "claude-subscription", Credentials: "/unused"}}
		cfg.Orchestrator.Budget = config.Budget{Poll: 20 * time.Millisecond, MaxStale: time.Hour, Recheck: 20 * time.Millisecond, NotifyAfter: 5}
	}, func(o *Options) { o.BudgetReader = func(config.Account) (budget.Reader, error) { return r, nil } })
	require.Eventually(t, func() bool { return budgetOf(t, n, "sub").State == "readable" }, 5*time.Second, 10*time.Millisecond)
	require.GreaterOrEqual(t, r.count(), 5, "four failed reads came first")
	select {
	case m := <-n.events:
		t.Fatalf("a fault that clears within the rechecks is told to no one, got %q", m.Text)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestTheConfiguredRecheckAndCountReachTheBook(t *testing.T) {
	yes := true
	cfg := &config.Config{}
	cfg.Orchestrator.Accounts = []config.Account{{Name: "sub", Metered: &yes, Reader: "claude-subscription", Credentials: "/unused"}}
	cfg.Orchestrator.Budget = config.Budget{Poll: time.Hour, MaxStale: time.Hour, Recheck: 50 * time.Millisecond, NotifyAfter: 2}
	inbox := operatorInbox{got: make(chan core.Message, 4)}
	r := &switchReader{}
	r.fail(&budget.TransientError{Err: errors.New("usage endpoint answered HTTP 503")})
	book := newBudget(context.Background(), cfg, inbox, func(config.Account) (budget.Reader, error) { return r, nil })

	before := time.Now()
	book.Poll(context.Background())
	assert.WithinRange(t, book.Status("sub").RetryAt, before.Add(50*time.Millisecond), time.Now().Add(50*time.Millisecond), "rechecked after budget.recheck")
	assert.Empty(t, inbox.got, "one failed read")

	time.Sleep(60 * time.Millisecond)
	book.Poll(context.Background())
	require.Len(t, inbox.got, 1, "told at budget.notify_after")
	assert.Contains(t, (<-inbox.got).Text, `account "sub" cannot be read (usage endpoint answered HTTP 503)`)
}

func TestTheNodeRechecksAFailedReadWithoutWaitingForThePoll(t *testing.T) {
	yes := true
	r := &switchReader{}
	// Failing from the first read: a read that succeeds is next due an hour on.
	r.fail(errors.New("usage endpoint refused the login's token (HTTP 401)"))
	n := startNodeWith(t, map[string]string{"a": ""}, func(_, _ string, cfg *config.Config) {
		cfg.Orchestrator.Accounts = []config.Account{{Name: "sub", Metered: &yes, Reader: "claude-subscription", Credentials: "/unused"}}
		cfg.Orchestrator.Budget = config.Budget{Poll: time.Hour, MaxStale: time.Hour, Recheck: 20 * time.Millisecond, NotifyAfter: 3}
	}, func(o *Options) { o.BudgetReader = func(config.Account) (budget.Reader, error) { return r, nil } })
	got := n.next(t)
	assert.Contains(t, got.Text, `account "sub" cannot be read (usage endpoint refused the login's token (HTTP 401))`, "three reads failed within the hour's poll")
}

// A subscription account's figure comes from its agents' status lines
// (ADR-0110): the node reads nothing for it, starts it unknown, takes an
// agent's report on the gate socket as the account's figure, and keeps it
// across a restart.
func TestASubscriptionsFigureIsTakenFromItsAgentsReports(t *testing.T) {
	yes := true
	var state string
	n := startNodeWith(t, map[string]string{"a": ""}, func(_, _ string, cfg *config.Config) {
		cfg.Orchestrator.Accounts = []config.Account{{Name: "sub", Metered: &yes, Reader: "claude-subscription"}}
		cfg.Profiles[0].Account = "sub"
		state = cfg.Orchestrator.StateDir
	})
	sub := budgetOf(t, n, "sub")
	assert.Equal(t, "unknown", sub.State)
	assert.Equal(t, "no figure reported yet", sub.Unknown)
	assert.True(t, sub.Headroom, "one dispatch may go ahead to fetch a figure")

	ctx := context.Background()
	resets := time.Now().Add(3 * time.Hour).Truncate(time.Second).UTC()
	f := budget.Figure{Week: budget.Window{Left: 64, Resets: resets}, FiveHour: budget.Window{Left: 31}}
	require.NoError(t, budget.PostReport(ctx, n.gateSock, "a", budget.Report{Figure: &f, Called: true}))
	sub = budgetOf(t, n, "sub")
	assert.Equal(t, "readable", sub.State)
	require.NotNil(t, sub.Week)
	assert.InDelta(t, 64, sub.Week.Left, 1e-9)
	assert.True(t, resets.Equal(sub.Week.Resets))
	assert.InDelta(t, 31, sub.FiveHour.Left, 1e-9)
	assert.True(t, sub.Headroom)
	assert.ErrorContains(t, budget.PostReport(ctx, n.gateSock, "nobody", budget.Report{Figure: &f}), "HTTP 404")

	info, err := os.Stat(filepath.Join(state, budgetFiguresFile))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	n.restart(t)
	sub = budgetOf(t, n, "sub")
	assert.Equal(t, "readable", sub.State, "the figure is kept across a restart")
	assert.InDelta(t, 31, sub.FiveHour.Left, 1e-9)
}

// An agent's calls with no limits make its account's figure a fault the
// operator is told of (ADR-0110 point 7).
func TestCallsWithNoLimitsAreAFaultTheOperatorIsToldOf(t *testing.T) {
	yes := true
	n := startNodeWith(t, map[string]string{"a": ""}, func(_, _ string, cfg *config.Config) {
		cfg.Orchestrator.Accounts = []config.Account{{Name: "sub", Metered: &yes, Reader: "claude-subscription"}}
		cfg.Profiles[0].Account = "sub"
	})
	require.NoError(t, budget.PostReport(context.Background(), n.gateSock, "a", budget.Report{Called: true}))
	got := n.next(t)
	assert.Contains(t, got.Text, `account "sub" cannot be read (its agent's model calls carry no rate limits`)
	assert.Equal(t, "fault", budgetOf(t, n, "sub").State)
}

// Every agent is started with pao's status line, which reports its limits.
func TestEveryAgentIsGivenPaosStatusLine(t *testing.T) {
	l, err := backendLaunch(time.Minute)
	require.NoError(t, err)
	assert.True(t, strings.HasSuffix(l.StatusLine, "' statusline"), l.StatusLine)
	assert.True(t, strings.HasPrefix(l.StatusLine, "'/"), "this program, by its path")
}

func TestWorkspaceFollowerReportsOnlyCompleteNativeLimits(t *testing.T) {
	enabled := true
	o := config.Orchestrator{Accounts: []config.Account{{Name: "work", WorkspaceID: "one", Metered: &enabled, Reader: "codex-subscription"}}}
	book := budget.New(o.Accounts, accountReader)
	f := followers{budgetReader: workspaceReader(o, book)}
	p := core.Profile{Account: "work", WorkspaceID: "one", Backend: "codex"}
	p.Transcript.Format = "codex"
	at := time.Now().UTC().Truncate(time.Second)
	line := `{"timestamp":"` + at.Format(time.RFC3339) + `","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":99999}},"rate_limits":{"limit_id":"codex","secondary":{"window_minutes":300,"used_percent":0},"primary":{"window_minutes":10080,"used_percent":37.5}}}}`
	parse := func(rd core.TranscriptReader, s string) {
		entries, err := rd.Parse([]byte(s))
		require.NoError(t, err)
		require.Empty(t, entries)
	}
	parse(readers["codex"], line)
	p.WorkspaceID = "other"
	parse(f.reader(p, ""), line)
	p.WorkspaceID = "one"
	rd := f.reader(p, "")
	for _, bad := range []string{strings.Replace(line, "codex", "other", 1), strings.Replace(line, "37.5", "-1", 1), strings.Replace(line, "37.5", "null", 1), strings.Replace(line, "37.5", `"private"`, 1), strings.Replace(line, "300", "60", 1), strings.Replace(line, "rate_limits", "missing", 1)} {
		parse(rd, bad)
	}
	require.Equal(t, budget.Unknown, book.Status("work").State)
	parse(rd, line)
	got := book.Status("work")
	require.Equal(t, budget.Readable, got.State)
	require.Equal(t, 100.0, got.Figure.FiveHour.Left)
	require.Equal(t, 62.5, got.Figure.Week.Left)
	require.True(t, got.ReadAt.Equal(at))
}

func TestCodexAllowanceAcrossWorkerReplacement(t *testing.T) {
	enabled := true
	o := config.Orchestrator{Accounts: []config.Account{
		{Name: "work", WorkspaceID: "one", Metered: &enabled, Reader: "codex-subscription"},
		{Name: "personal", WorkspaceID: "two", Metered: &enabled, Reader: "codex-subscription"},
	}}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	reset := now.Add(5 * time.Hour)
	file := filepath.Join(t.TempDir(), "figures")
	open := func() *budget.Book {
		return budget.New(o.Accounts, accountReader, budget.WithClock(func() time.Time { return now }),
			budget.WithFigures(file), budget.WithMaxStale(time.Hour))
	}
	book := open()
	report := func(name, account, workspace string, at time.Time, used int) {
		t.Helper()
		f := followers{budgetReader: workspaceReader(o, book)}
		p := core.Profile{Name: name, Account: account, WorkspaceID: workspace, Backend: "codex"}
		p.Transcript.Format = "codex"
		line := fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":{"limit_id":"codex","primary":{"window_minutes":300,"used_percent":%d,"resets_at":%d},"secondary":{"window_minutes":10080,"used_percent":15}}}}`, at.Format(time.RFC3339), used, reset.Unix())
		_, err := f.reader(p, "").Parse([]byte(line))
		require.NoError(t, err)
	}
	rule := core.BudgetRule{}
	report("first", "work", "one", now, 20)
	require.True(t, book.Headroom("work", rule))
	now = now.Add(time.Second)
	report("first", "work", "one", now, 101)
	require.Equal(t, 85.0, book.Status("work").Figure.Week.Left)
	require.Zero(t, book.Status("work").Figure.FiveHour.Left)
	report("other", "personal", "two", now, 10)
	require.False(t, book.Headroom("work", rule))
	require.Equal(t, budget.Readable, book.Status("personal").State)
	require.True(t, book.Headroom("personal", rule))

	book = open()
	now = now.Add(time.Minute)
	report("replacement", "work", "one", now.Add(-2*time.Minute), 0)
	report("wrong-owner", "work", "two", now, 0)
	require.False(t, book.Headroom("work", rule))
	require.False(t, book.Admit("work", rule).Bootstrap)
	require.True(t, book.Status("work").Figure.FiveHour.Resets.Equal(reset))

	now = reset.Add(-time.Second)
	book = open()
	status := book.Status("work")
	require.Equal(t, budget.Unknown, status.State)
	require.False(t, book.Admit("work", rule).Allowed)
	require.True(t, book.Status("work").Bootstrap.IsZero())
	accounts := budgetJSON(book)()
	require.Len(t, accounts, 2)
	require.Equal(t, "work", accounts[1].Account)
	require.False(t, accounts[1].Headroom)
	require.True(t, accounts[1].FiveHour.Resets.Equal(reset))
	require.True(t, book.Headroom("personal", rule))
	now = reset
	require.True(t, book.Admit("work", rule).Bootstrap)
	book = open()
	require.True(t, book.Status("work").Bootstrap.Equal(now))
	require.True(t, book.Headroom("personal", rule))
	require.False(t, book.Admit("work", rule).Bootstrap)
	require.False(t, book.Headroom("work", rule))
	reset = now.Add(5 * time.Hour)
	report("replacement", "work", "one", now, 20)
	require.True(t, book.Headroom("work", rule))
	require.Equal(t, 80.0, book.Status("work").Figure.FiveHour.Left)
	now = now.Add(2 * time.Hour)
	require.Equal(t, budget.Unknown, book.Status("work").State)
}

func TestWeeklyWorkspaceBudget(t *testing.T) {
	enabled := true
	o := config.Orchestrator{Accounts: []config.Account{{Name: "work", WorkspaceID: "one", Metered: &enabled, Reader: "codex-subscription-weekly"}}}
	now := time.Now().UTC().Truncate(time.Second)
	file := filepath.Join(t.TempDir(), "figures")
	open := func() *budget.Book {
		return budget.New(o.Accounts, accountReader, budget.WithClock(func() time.Time { return now }), budget.WithFigures(file), budget.WithMaxStale(time.Hour))
	}
	book := open()
	p := core.Profile{Account: "work", WorkspaceID: "one", Backend: "codex"}
	p.Transcript.Format = "codex"
	parse := func(limits string) {
		t.Helper()
		f := followers{budgetReader: workspaceReader(o, book)}
		line := fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":%s}}`, now.Format(time.RFC3339), limits)
		_, err := f.reader(p, "").Parse([]byte(line))
		require.NoError(t, err)
	}
	const weekly = `{"limit_id":"codex","primary":null,"secondary":{"window_minutes":10080,"used_percent":35}}`
	for _, bad := range []string{strings.Replace(weekly, "null", "{}", 1), strings.Replace(weekly, "null", `{"window_minutes":300,"used_percent":0}`, 1), strings.Replace(weekly, "10080", "300", 1), strings.Replace(weekly, "35", "-1", 1), strings.Replace(weekly, "codex", "other", 1)} {
		parse(bad)
	}
	require.Equal(t, budget.Unknown, book.Status("work").State)
	require.Contains(t, book.Status("work").Unknown, "unsupported")
	five := core.BudgetRule{Windows: []string{core.WindowFiveHour}}
	require.False(t, book.Admit("work", five).Allowed)
	parse(weekly)
	book = open()
	row := budgetJSON(book)()[0]
	require.Equal(t, "readable", row.State)
	require.Nil(t, row.FiveHour)
	require.Equal(t, 65.0, row.Week.Left)
	require.True(t, row.Headroom)
	require.False(t, book.Headroom("work", five))
	require.False(t, book.Headroom("work", core.BudgetRule{Floor: 65}))
	require.True(t, book.Headroom("work", core.BudgetRule{Windows: []string{core.WindowWeek}, Floor: 64}))
	now = now.Add(time.Second)
	parse(strings.Replace(weekly, "35", "100.5", 1))
	book = open()
	row = budgetJSON(book)()[0]
	require.Zero(t, row.Week.Left)
	require.False(t, row.Headroom)
	require.False(t, book.Admit("work", core.BudgetRule{}).Allowed)
	now = now.Add(time.Second)
	parse(weekly)
	now = now.Add(2 * time.Hour)
	row = budgetJSON(book)()[0]
	require.Equal(t, "unknown", row.State)
	require.Nil(t, row.FiveHour)
	require.Equal(t, 65.0, row.Week.Left)
	require.True(t, book.Admit("work", core.BudgetRule{}).Bootstrap)
	o.Accounts[0].Reader = "codex-subscription"
	book = open()
	parse(weekly)
	require.Zero(t, book.Status("work").ReadAt)
	require.False(t, book.Admit("work", core.BudgetRule{}).Allowed)
}

func TestWorkspaceWindowMismatch(t *testing.T) {
	enabled := true
	o := config.Orchestrator{Accounts: []config.Account{{Name: "work", WorkspaceID: "one", Metered: &enabled, Reader: "codex-subscription"}}}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	file := filepath.Join(t.TempDir(), "figures")
	open := func() *budget.Book {
		return budget.New(o.Accounts, accountReader, budget.WithClock(func() time.Time { return now }), budget.WithMaxStale(time.Hour), budget.WithFigures(file))
	}
	book := open()
	report := func(agent string, at time.Time, limits string) {
		t.Helper()
		f := followers{budgetReader: workspaceReader(o, book)}
		p := core.Profile{Name: agent, Account: "work", WorkspaceID: "one", Backend: "codex"}
		p.Transcript.Format = "codex"
		line := fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":%s}}`, at.Format(time.RFC3339), limits)
		_, err := f.reader(p, "").Parse([]byte(line))
		require.NoError(t, err)
	}
	const weekly = `{"limit_id":"codex","primary":{"window_minutes":10080,"used_percent":10}}`
	const full = `{"limit_id":"codex","primary":{"window_minutes":300,"used_percent":15},"secondary":{"window_minutes":10080,"used_percent":10}}`
	rule := core.BudgetRule{}
	require.Contains(t, book.Status("work").Unknown, "no figure")
	report("first", now, weekly)
	book = open()
	require.Contains(t, book.Status("work").Unknown, "unsupported")
	require.Zero(t, book.Status("work").ReadAt)
	now = now.Add(time.Minute)
	report("first", now, full)
	good := now
	now = now.Add(time.Minute)
	for _, bad := range []string{"null", "{}", strings.Replace(weekly, "codex", "other", 1), strings.Replace(weekly, "10}", "null}", 1)} {
		report("second", now, bad)
		require.Equal(t, budget.Readable, book.Status("work").State)
	}
	report("second", now, weekly)
	book = open()
	report("first", good.Add(time.Second), full)
	row := budgetJSON(book)()[0]
	require.Equal(t, "unknown", row.State)
	require.Contains(t, row.Unknown, "unsupported")
	require.True(t, row.ReadAt.Equal(good))
	require.Equal(t, 85.0, row.FiveHour.Left)
	require.True(t, book.Admit("work", rule).Bootstrap)
	book = open()
	require.False(t, book.Admit("work", rule).Allowed)
	now = now.Add(time.Second)
	report("second", now, full)
	require.Equal(t, budget.Readable, open().Status("work").State)
	require.True(t, book.Headroom("work", rule))
	// Let the previous probe reservation lapse before testing the hold.
	now = now.Add(2 * time.Hour)
	report("first", now, strings.Replace(full, "15", "100", 1))
	now = now.Add(time.Second)
	report("second", now, weekly)
	book = open()
	require.False(t, book.Headroom("work", rule))
	now = now.Add(time.Hour)
	require.True(t, book.Admit("work", rule).Bootstrap)
}

func TestWorkspaceTerminalUsageLimit(t *testing.T) {
	for name, code := range map[string]string{
		"usage": `"usage_limit_exceeded"`,
		"rate":  `"rate_limit_exceeded"`,
		"retry": `{"response_too_many_failed_attempts":{"http_status_code":429}}`,
	} {
		t.Run(name, func(t *testing.T) { checkWorkspaceLimit(t, code) })
	}
}

func checkWorkspaceLimit(t *testing.T, code string) {
	enabled := true
	o := config.Orchestrator{Accounts: []config.Account{{Name: "work", WorkspaceID: "one", Metered: &enabled, Reader: "codex-subscription"}}}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	file := filepath.Join(t.TempDir(), "figures")
	open := func() *budget.Book {
		return budget.New(o.Accounts, accountReader, budget.WithClock(func() time.Time { return now }), budget.WithMaxStale(time.Hour), budget.WithFigures(file))
	}
	book := open()
	rule := core.BudgetRule{}
	good := core.BudgetFigure{Week: core.BudgetWindow{Left: 58}, FiveHour: core.BudgetWindow{Left: 77}}
	book.ReportWorkspace("work", "one", good, now)
	now = now.Add(time.Minute)
	hit := now
	f := followers{budgetReader: workspaceReader(o, book)}
	p := core.Profile{Name: "worker", Account: "work", WorkspaceID: "one", Backend: "codex"}
	p.Transcript.Format = "codex"
	rd := f.reader(p, "")
	line := fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"task_complete","turn_id":"turn","error":{"message":"private","codex_error_info":%s}}}`, now.Format(time.RFC3339), code)
	_, err := readers["codex"].Parse([]byte(line))
	require.NoError(t, err)
	for _, other := range []string{strings.Replace(line, "task_complete", "error", 1), strings.Replace(line, `"turn"`, `""`, 1), strings.Replace(line, code, `"unauthorized"`, 1), strings.Replace(line, code, `{"response_too_many_failed_attempts":{"http_status_code":503}}`, 1)} {
		_, err = rd.Parse([]byte(other))
		require.NoError(t, err)
	}
	book.ReportWorkspaceLimit("work", "another", now)
	book.ReportWorkspaceLimit("work", "one", now.Add(time.Minute))
	book.ReportWorkspaceLimit("work", "one", now.Add(-2*time.Minute))
	require.True(t, book.Headroom("work", rule))
	_, err = rd.Parse([]byte(line))
	require.NoError(t, err)
	book = open()
	book.ReportWorkspace("work", "one", good, hit)
	row := budgetJSON(book)()[0]
	require.Equal(t, "unknown", row.State)
	require.Contains(t, row.Unknown, "usage limit")
	require.NotContains(t, row.Unknown, "private")
	require.Equal(t, 77.0, row.FiveHour.Left)
	require.False(t, book.Admit("work", rule).Allowed)
	now = now.Add(time.Hour)
	require.True(t, book.Admit("work", rule).Bootstrap)
	book = open()
	require.False(t, book.Admit("work", rule).Allowed)
	book.ReportWorkspace("work", "one", good, now)
	require.True(t, open().Headroom("work", rule))

	spent := good
	spent.FiveHour.Left = 0
	spent.FiveHour.Resets = now.Add(3 * time.Hour)
	now = now.Add(time.Minute)
	book.ReportWorkspace("work", "one", spent, now)
	book.ReportWorkspaceLimit("work", "one", now)
	now = now.Add(2 * time.Hour)
	require.False(t, open().Admit("work", rule).Allowed)
	now = spent.FiveHour.Resets
	require.True(t, open().Admit("work", rule).Bootstrap)
}

type selectedTranscript struct {
	core.TranscriptReader
	file string
}

func (r *selectedTranscript) LocateTranscript(string) (string, error) {
	if r.file == "" {
		return "", errors.New("launch record missing")
	}
	return r.file, nil
}

func TestMeteringKeepsTheSelectedTranscript(t *testing.T) {
	enabled := true
	o := config.Orchestrator{Accounts: []config.Account{{Name: "work", WorkspaceID: "one", Metered: &enabled, Reader: "codex-subscription"}}}
	book := budget.New(o.Accounts, accountReader)
	p := core.Profile{Name: "worker", Account: "work", WorkspaceID: "one", Backend: "codex"}
	p.Transcript.Format = "codex"
	p.Compact.Reader = "codex"
	p.Compact.Window = 1000
	p.Workdir = t.TempDir()
	path := builtin.Table().TranscriptDirs()[p.Backend](t.TempDir(), p.Workdir)
	sessions := filepath.Join(path, "live", "sessions")
	require.NoError(t, os.MkdirAll(sessions, 0700))
	selected := &selectedTranscript{TranscriptReader: readers["codex"], file: filepath.Join(path, "selected.jsonl")}
	f := followers{formats: transcriptReaders{"codex": selected}, budgetReader: workspaceReader(o, book), gauge: &compact.Gauge{}}
	line := fmt.Sprintf(`{"timestamp":"%s","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":125}},"rate_limits":{"limit_id":"codex","primary":{"window_minutes":300,"used_percent":23},"secondary":{"window_minutes":10080,"used_percent":42}}}}`, time.Now().UTC().Format(time.RFC3339Nano))
	require.NoError(t, os.WriteFile(selected.file, []byte(line+"\n"), 0600))
	// A valid older conversation in the private home must not supply
	// context or usage for the currently selected launch.
	const id = "0194f308-24e8-78a1-9522-05d06fbb76d1"
	old := filepath.Join(sessions, "rollout-"+id+".jsonl")
	meta := fmt.Sprintf(`{"type":"session_meta","payload":{"cwd":%q,"id":%q,"source":"cli"}}`, p.Workdir, id)
	require.NoError(t, os.WriteFile(old, []byte(meta+"\n"+strings.Replace(line, "125}", "999}", 1)+"\n"), 0600))
	fallback, err := mirror.LocateFor(path, readers[p.Transcript.Format])
	require.NoError(t, err)
	require.Equal(t, old, fallback)
	rd := f.reader(p, path)
	got, err := mirror.LocateFor(path, rd)
	require.NoError(t, err)
	require.Equal(t, selected.file, got)
	usage, ok := f.gauge.Latest(p.Name)
	require.True(t, ok)
	require.Equal(t, 125, usage.Tokens)
	require.Equal(t, budget.Unknown, book.Status("work").State, "context recovery cannot spend or refresh allowance")
	_, err = rd.Parse([]byte(line))
	require.NoError(t, err)
	require.Equal(t, 77.0, book.Status("work").Figure.FiveHour.Left)
	selected.file = ""
	_, err = mirror.LocateFor(path, rd)
	require.ErrorContains(t, err, "launch record missing")
}
