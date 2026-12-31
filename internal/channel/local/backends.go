package local

import (
	"context"
	"net/http"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// WithBackends serves the backends in use at GET /v1/backends.
func WithBackends(list func() ([]apitypes.BackendJSON, error)) Option {
	return func(s *Server) { s.backends = list }
}

func (s *Server) registerBackends(mux *http.ServeMux) {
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

// Backends lists the backends in use on the node.
func (c *Client) Backends(ctx context.Context) ([]apitypes.BackendJSON, error) {
	var out []apitypes.BackendJSON
	err := c.do(ctx, http.MethodGet, "/v1/backends", nil, http.StatusOK, &out)
	return out, err
}
