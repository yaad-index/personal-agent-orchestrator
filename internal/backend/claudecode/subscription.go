package claudecode

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// SubscriptionReader is the name an account's reader gives to take a Claude
// Code subscription login's figure.
const SubscriptionReader = "claude-subscription"

// Meters implements backend.Meterer: a subscription login's figure is
// reported by its agents, from the limits Claude Code gives the status line
// pao installs (ADR-0110). pao calls no usage endpoint for it.
func (Adapter) Meters() map[string]backend.Meter {
	return map[string]backend.Meter{
		SubscriptionReader: {
			Reported: true,
			Login: &backend.Login{
				Host: APIHost, Env: LoginEnv, Lasts: LoginLasts,
				RenewCommand: "claude setup-token",
			},
		},
	}
}

var _ backend.Meterer = Adapter{}

var _ backend.StatusLiner = Adapter{}

// statusInput is the part of what Claude Code gives a status-line command
// that pao reads: the login's limits, which it gives only once a model call
// has answered, and the time spent in model calls so far.
type statusInput struct {
	RateLimits *struct {
		FiveHour *statusWindow `json:"five_hour"`
		SevenDay *statusWindow `json:"seven_day"`
	} `json:"rate_limits"`
	Cost struct {
		APIDurationMS float64 `json:"total_api_duration_ms"`
	} `json:"cost"`
}

type statusWindow struct {
	UsedPercentage *float64 `json:"used_percentage"`
	// ResetsAt is in seconds since the epoch.
	ResetsAt *float64 `json:"resets_at"`
}

// maxStatusInput bounds what is read of a status-line command's input.
const maxStatusInput = 1 << 20

// ParseStatusLine implements backend.StatusLiner. The share left of each
// window is 100 minus the share used. Limits with a window missing, or a
// share outside 0-100, are an error: nothing is assumed of a figure that was
// not given (ADR-0035 point 1). No limits at all is no figure, with Called
// saying whether a model call has been made.
func (Adapter) ParseStatusLine(r io.Reader) (core.BudgetReport, error) {
	var in statusInput
	if err := json.NewDecoder(io.LimitReader(r, maxStatusInput)).Decode(&in); err != nil {
		return core.BudgetReport{}, errors.New("the status line's input is not the expected JSON")
	}
	out := core.BudgetReport{Called: in.Cost.APIDurationMS > 0}
	if in.RateLimits == nil {
		return out, nil
	}
	week, err := statusWindowOf("seven_day", in.RateLimits.SevenDay)
	if err != nil {
		return core.BudgetReport{}, err
	}
	five, err := statusWindowOf("five_hour", in.RateLimits.FiveHour)
	if err != nil {
		return core.BudgetReport{}, err
	}
	out.Figure = &core.BudgetFigure{Week: week, FiveHour: five}
	out.Called = true
	return out, nil
}

func statusWindowOf(name string, w *statusWindow) (core.BudgetWindow, error) {
	if w == nil || w.UsedPercentage == nil {
		return core.BudgetWindow{}, fmt.Errorf("the status line's limits have no %s share used", name)
	}
	u := *w.UsedPercentage
	if u < 0 || u > 100 {
		return core.BudgetWindow{}, fmt.Errorf("the status line's %s share used %v is outside 0-100", name, u)
	}
	out := core.BudgetWindow{Left: 100 - u}
	if w.ResetsAt != nil && *w.ResetsAt > 0 {
		out.Resets = time.Unix(int64(*w.ResetsAt), 0).UTC()
	}
	return out, nil
}

// statusLine is the "statusLine" setting that installs command as the status
// line. A command that fails draws nothing: the status line is never a gate.
func statusLine(command string) map[string]any {
	return map[string]any{"type": "command", "command": command, "padding": 0}
}
