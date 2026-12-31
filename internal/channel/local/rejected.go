package local

import (
	"context"
	"net/http"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// RejectedAPI is the operator's reading of the rejected-inbound record. There is
// no write and no way to act on an entry here: the record is inert (ADR-0020
// point 8).
type RejectedAPI interface {
	Rejected(ctx context.Context) ([]apitypes.RejectedJSON, error)
}

// WithRejected serves the rejected-inbound listing.
func WithRejected(a RejectedAPI) Option { return func(s *Server) { s.rejected = a } }

func (s *Server) registerRejected(mux *http.ServeMux) {
	if s.rejected == nil {
		return
	}
	mux.HandleFunc("GET /v1/inbound/rejected", s.auth(s.listRejected))
}

func (s *Server) listRejected(w http.ResponseWriter, r *http.Request) {
	out, err := s.rejected.Rejected(r.Context())
	if err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	if out == nil {
		out = []apitypes.RejectedJSON{}
	}
	writeJSON(w, http.StatusOK, out)
}

// Rejected lists the rejected inbounds, the most recent first.
func (c *Client) Rejected(ctx context.Context) ([]apitypes.RejectedJSON, error) {
	var out []apitypes.RejectedJSON
	err := c.do(ctx, http.MethodGet, "/v1/inbound/rejected", nil, http.StatusOK, &out)
	return out, err
}
