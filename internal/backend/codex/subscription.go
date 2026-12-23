package codex

import (
	"encoding/json"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

func (Adapter) Meters() map[string]backend.Meter {
	return map[string]backend.Meter{
		"codex-subscription-weekly": {
			Reported: true, WeeklyOnly: true,
			Transcript: func(report func(core.BudgetFigure, time.Time), unsupported func(time.Time)) core.TranscriptReader {
				return Reader{weeklyOnly: true, report: report, unsupported: unsupported}
			},
		},
		"codex-subscription": {
			Reported: true,
			Transcript: func(report func(core.BudgetFigure, time.Time), unsupported func(time.Time)) core.TranscriptReader {
				return Reader{report: report, unsupported: unsupported}
			},
		},
	}
}

type limitWindow struct {
	Used    *float64 `json:"used_percent"`
	Minutes int      `json:"window_minutes"`
	Reset   int64    `json:"resets_at"`
}

type limitStatus int

const (
	noLimits limitStatus = iota
	unsupportedWindows
	knownLimits
)

// Only the account-wide bucket and the configured set of windows
// describe the allowance. Token totals measure context, not quota.
func limits(data []byte, weeklyOnly bool) (core.BudgetFigure, limitStatus) {
	var r struct {
		ID                 string `json:"limit_id"`
		Primary, Secondary *limitWindow
	}
	var f core.BudgetFigure
	if json.Unmarshal(data, &r) != nil || r.ID != "codex" {
		return f, noLimits
	}
	short, long := r.Primary, r.Secondary
	if long == nil || (short != nil && short.Minutes > long.Minutes) {
		short, long = long, short
	}
	if long == nil {
		return f, noLimits
	}
	for _, w := range []*limitWindow{short, long} {
		if w != nil && (w.Minutes <= 0 || w.Used == nil || *w.Used < 0) {
			return f, noLimits
		}
	}
	if long.Minutes != 10080 || (short == nil) != weeklyOnly || (short != nil && short.Minutes != 300) {
		return f, unsupportedWindows
	}
	for _, pair := range []struct {
		src *limitWindow
		dst *core.BudgetWindow
	}{{short, &f.FiveHour}, {long, &f.Week}} {
		w := pair.src
		if w == nil {
			continue
		}
		// Codex permits usage above 100%. Keep the reset and replace
		// any earlier positive balance with an exhausted window.
		pair.dst.Left = max(0, 100-*w.Used)
		if w.Reset > 0 && w.Reset <= 253402300799 {
			pair.dst.Resets = time.Unix(w.Reset, 0).UTC()
		}
	}
	return f, knownLimits
}
