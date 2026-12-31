package adminapi

import (
	"net/http"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// WithBackends serves the backends in use at GET /v1/backends.
func WithBackends(list func() ([]apitypes.BackendJSON, error)) Option {
	return func(s *Server) { s.backends = list }
}

func (s *Server) registerBackends(mux routeRegistrar) {
	if s.backends == nil {
		return
	}
	mux.HandleFunc("GET /v1/backends", s.auth(func(w http.ResponseWriter, _ *http.Request) {
		list, err := s.backends()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, list)
	}))
}
