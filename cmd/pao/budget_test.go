package main

import (
	"bytes"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

func TestBudgetShowsEachAccountsStateFigureAndHeadroom(t *testing.T) {
	at := time.Date(2026, 11, 21, 18, 0, 0, 0, time.UTC)
	s := newStubNode(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, []apitypes.BudgetJSON{
			{Account: "local", State: "unmetered", Since: at, Headroom: true},
			{Account: "weekly", State: "readable", Week: &apitypes.BudgetWindowJSON{Left: 62}, ReadAt: at, Headroom: true},
			{Account: "stale", State: "unknown", Week: &apitypes.BudgetWindowJSON{Left: 12}, ReadAt: at, Since: at},
			{Account: "sub", State: "readable", Week: &apitypes.BudgetWindowJSON{Left: 93}, FiveHour: &apitypes.BudgetWindowJSON{Left: 54}, ReadAt: at, Since: at, Headroom: true},
			{Account: "work", State: "fault", Fault: "usage endpoint refused the login's token (HTTP 401)", Since: at},
			{Account: "busy", State: "readable", Week: &apitypes.BudgetWindowJSON{Left: 80, Resets: at.Add(time.Hour)}, FiveHour: &apitypes.BudgetWindowJSON{Left: 40}, ReadAt: at, Since: at, Headroom: true,
				Retrying: "usage endpoint answered HTTP 429", RetryAt: at.Add(5 * time.Minute)},
			{Account: "gone", State: "fault", Fault: "usage endpoint answered HTTP 503", Since: at, RetryAt: at.Add(10 * time.Minute)},
		})
	})
	var out bytes.Buffer
	require.NoError(t, BudgetShowCmd{NodeFlags: s.flags(t)}.run(&out))
	assert.Equal(t, "GET /v1/budget", s.path)
	assert.Regexp(t, `weekly\s+readable\s+week 62% left\s+read `, out.String())
	assert.Contains(t, out.String(), "last: week 12% left, read ")
	assert.Regexp(t, `local\s+unmetered\s+no budget\s+headroom`, out.String())
	assert.Regexp(t, `sub\s+readable\s+week 93% left\s+five-hour 54% left\s+read 2026-11-21T18:00:00Z\s+headroom`, out.String())
	assert.Regexp(t, `work\s+fault\s+FAULT since 2026-11-21T18:00:00Z\s+usage endpoint refused the login's token \(HTTP 401\)\s+no headroom`, out.String())
	assert.Contains(t, out.String(), "read 2026-11-21T18:00:00Z (last read failed: usage endpoint answered HTTP 429; again at 2026-11-21T18:05:00Z)")
	assert.Contains(t, out.String(), "week resets 2026-11-21T19:00:00Z")
	assert.Regexp(t, `gone\s+fault\s+FAULT since 2026-11-21T18:00:00Z\s+usage endpoint answered HTTP 503\s+again at 2026-11-21T18:10:00Z\s+no headroom`, out.String())
}

func TestBudgetWithNoAccountsSaysSo(t *testing.T) {
	s := newStubNode(t, func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, []apitypes.BudgetJSON{}) })
	var out bytes.Buffer
	require.NoError(t, BudgetShowCmd{NodeFlags: s.flags(t)}.run(&out))
	assert.Equal(t, "no accounts configured\n", out.String())
}

func TestBudgetShowsAnUnknownFigure(t *testing.T) {
	at := time.Date(2026, 12, 19, 14, 0, 0, 0, time.UTC)
	s := newStubNode(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, []apitypes.BudgetJSON{
			{Account: "reset", State: "readable", Week: &apitypes.BudgetWindowJSON{Left: 70}, FiveHour: &apitypes.BudgetWindowJSON{Left: 0, Resets: at}, ReadAt: at.Add(-time.Minute), Bootstrap: at.Add(time.Second)},
			{Account: "fresh", State: "unknown", Unknown: "no figure reported yet", Since: at, Headroom: true},
			{Account: "idle", State: "unknown", Unknown: "the last figure, reported 2026-12-19T13:00:00Z, is older than 15m0s", Since: at,
				Week: &apitypes.BudgetWindowJSON{Left: 70}, FiveHour: &apitypes.BudgetWindowJSON{Left: 12}, ReadAt: at.Add(-time.Hour), Bootstrap: at.Add(time.Minute)},
		})
	})
	var out bytes.Buffer
	require.NoError(t, BudgetShowCmd{NodeFlags: s.flags(t)}.run(&out))
	assert.Contains(t, out.String(), "no headroom (last dispatch with the figure unknown at 2026-12-19T14:00:01Z)")
	assert.Regexp(t, `fresh\s+unknown\s+UNKNOWN since 2026-12-19T14:00:00Z\s+no figure reported yet\s+headroom\n`, out.String())
	assert.Regexp(t, `idle\s+unknown\s+UNKNOWN since 2026-12-19T14:00:00Z\s+the last figure, reported 2026-12-19T13:00:00Z, is older than 15m0s\s+last: week 70% left, five-hour 12% left, read 2026-12-19T13:00:00Z\s+no headroom \(last dispatch with the figure unknown at 2026-12-19T14:01:00Z\)`, out.String())
}
