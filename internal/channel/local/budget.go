package local

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"
)

// BudgetWindowJSON is one of an account's limit windows.
type BudgetWindowJSON struct {
	// Left is the share of the window left, in percent.
	Left   float64   `json:"left"`
	Resets time.Time `json:"resets,omitzero"`
}

// BudgetJSON is one account's budget as last known (ADR-0035).
type BudgetJSON struct {
	Account string `json:"account"`
	// State is "unmetered", "readable", "unknown" or "fault".
	State    string            `json:"state"`
	Week     *BudgetWindowJSON `json:"week,omitempty"`
	FiveHour *BudgetWindowJSON `json:"five_hour,omitempty"`
	ReadAt   time.Time         `json:"read_at,omitzero"`
	Fault    string            `json:"fault,omitempty"`
	// Unknown says why the figure its agents report is unknown, when State is
	// "unknown" (ADR-0110); Week, FiveHour and ReadAt are then the last
	// figure reported, if any.
	Unknown string `json:"unknown,omitempty"`
	// Bootstrap is when a dispatch last went ahead on the account with its
	// figure unknown.
	Bootstrap time.Time `json:"bootstrap,omitzero"`
	// Retrying says why the last read failed for a reason that passes, while
	// the last good figure is kept; RetryAt is when it is read again.
	Retrying string    `json:"retrying,omitempty"`
	RetryAt  time.Time `json:"retry_at,omitzero"`
	Since    time.Time `json:"since"`
	// Headroom says whether work may be dispatched to an agent on the account.
	Headroom bool `json:"headroom"`
	// Override is the operator's budget override on the account, while one
	// holds (ADR-0108). It stands in only while State is "fault".
	Override *BudgetOverrideJSON `json:"override,omitempty"`
}

// BudgetOverrideJSON is an operator's budget override (ADR-0108).
type BudgetOverrideJSON struct {
	SetAt time.Time `json:"set_at"`
	Until time.Time `json:"until"`
}

// SetBudgetOverrideJSON asks for a budget override lasting For, a duration
// such as "2h"; empty takes the configured default.
type SetBudgetOverrideJSON struct {
	For string `json:"for,omitempty"`
}

// ErrNoBudgetOverride is clearing an account that has no override.
var ErrNoBudgetOverride = errors.New("the account has no budget override")

// BudgetOverrides is the operator's control of budget overrides (ADR-0108):
// placing one on a metered account whose figure cannot be read, for a time,
// and ending it. It is the operator's alone: it is served only to the
// operator's token and the management UI's session.
type BudgetOverrides interface {
	// Set places an override lasting d, or the configured default when d is
	// zero.
	Set(account string, d time.Duration) (BudgetOverrideJSON, error)
	// Clear ends an account's override, or is ErrNoBudgetOverride.
	Clear(account string) error
}

// WithBudget serves every account's budget at GET /v1/budget. It is read only.
func WithBudget(status func() []BudgetJSON) Option { return func(s *Server) { s.budget = status } }

// WithBudgetOverrides serves the operator's budget overrides at PUT and DELETE
// /v1/budget/{account}/override.
func WithBudgetOverrides(o BudgetOverrides) Option { return func(s *Server) { s.overrides = o } }

func (s *Server) registerBudget(mux *http.ServeMux) {
	if s.budget == nil {
		return
	}
	mux.HandleFunc("GET /v1/budget", s.auth(func(w http.ResponseWriter, _ *http.Request) {
		out := s.budget()
		if out == nil {
			out = []BudgetJSON{}
		}
		writeJSON(w, http.StatusOK, out)
	}))
	if s.overrides == nil {
		return
	}
	mux.HandleFunc("PUT /v1/budget/{account}/override", s.auth(func(w http.ResponseWriter, r *http.Request) {
		var req SetBudgetOverrideJSON
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "the body must be a JSON object, with an optional for")
			return
		}
		var d time.Duration
		if req.For != "" {
			var err error
			if d, err = time.ParseDuration(req.For); err != nil || d <= 0 {
				writeError(w, http.StatusBadRequest, "for must be a positive duration, such as 2h")
				return
			}
		}
		o, err := s.overrides.Set(r.PathValue("account"), d)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, o)
	}))
	mux.HandleFunc("DELETE /v1/budget/{account}/override", s.auth(func(w http.ResponseWriter, r *http.Request) {
		switch err := s.overrides.Clear(r.PathValue("account")); {
		case errors.Is(err, ErrNoBudgetOverride):
			writeError(w, http.StatusNotFound, err.Error())
		case err != nil:
			writeError(w, http.StatusInternalServerError, err.Error())
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
}

// SetBudgetOverride places an override on account lasting d, or the
// configured default when d is zero.
func (c *Client) SetBudgetOverride(ctx context.Context, account string, d time.Duration) (BudgetOverrideJSON, error) {
	var req SetBudgetOverrideJSON
	if d != 0 {
		req.For = d.String()
	}
	var out BudgetOverrideJSON
	err := c.do(ctx, http.MethodPut, "/v1/budget/"+url.PathEscape(account)+"/override", req, http.StatusOK, &out)
	return out, err
}

// ClearBudgetOverride ends account's override.
func (c *Client) ClearBudgetOverride(ctx context.Context, account string) error {
	return c.do(ctx, http.MethodDelete, "/v1/budget/"+url.PathEscape(account)+"/override", nil, http.StatusNoContent, nil)
}

// Budget returns every account's budget.
func (c *Client) Budget(ctx context.Context) ([]BudgetJSON, error) {
	var out []BudgetJSON
	err := c.do(ctx, http.MethodGet, "/v1/budget", nil, http.StatusOK, &out)
	return out, err
}
