package adminapi

import (
	"net/http"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// WithBudget serves every account's budget at GET /v1/budget. It is read only.
func WithBudget(status func() []apitypes.BudgetJSON) Option {
	return func(s *Server) { s.budget = status }
}

func (s *Server) registerBudget(mux *http.ServeMux) {
	if s.budget == nil {
		return
	}
	mux.HandleFunc("GET /v1/budget", s.auth(func(w http.ResponseWriter, _ *http.Request) {
		out := s.budget()
		if out == nil {
			out = []apitypes.BudgetJSON{}
		}
		writeJSON(w, http.StatusOK, out)
	}))
}
