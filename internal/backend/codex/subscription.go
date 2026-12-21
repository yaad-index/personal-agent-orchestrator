package codex

import (
	"encoding/json"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

func (Adapter) Meters() map[string]backend.Meter {
	return map[string]backend.Meter{
		"codex-subscription": {
			Reported: true,
			Transcript: func(report func(core.BudgetFigure, time.Time)) core.TranscriptReader {
				return Reader{report: report}
			},
		},
	}
}

type limitWindow struct {
	Used    *float64 `json:"used_percent"`
	Minutes int      `json:"window_minutes"`
	Reset   int64    `json:"resets_at"`
}

// Only the account-wide bucket and a complete pair of known windows
// describe the allowance. Token totals measure context, not quota.
func limits(data []byte) (core.BudgetFigure, bool) {
	var r struct {
		ID                 string `json:"limit_id"`
		Primary, Secondary limitWindow
	}
	var f core.BudgetFigure
	if json.Unmarshal(data, &r) != nil || r.ID != "codex" {
		return f, false
	}
	short, long := r.Primary, r.Secondary
	if short.Minutes > long.Minutes {
		short, long = long, short
	}
	if short.Minutes != 300 || long.Minutes != 10080 {
		return f, false
	}
	for _, pair := range []struct {
		src limitWindow
		dst *core.BudgetWindow
	}{{short, &f.FiveHour}, {long, &f.Week}} {
		w := pair.src
		if w.Used == nil || *w.Used < 0 || *w.Used > 100 {
			return f, false
		}
		pair.dst.Left = 100 - *w.Used
		if w.Reset > 0 && w.Reset <= 253402300799 {
			pair.dst.Resets = time.Unix(w.Reset, 0).UTC()
		}
	}
	return f, true
}
