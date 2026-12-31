package adminapi

import (
	"net/http"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// WithCaveats serves what pao does not enforce on this node at GET
// /v1/caveats, as f computes it from the node's state at each call.
func WithCaveats(f func() apitypes.CaveatsJSON) Option {
	return func(s *Server) { s.caveats = f }
}

func (s *Server) registerCaveats(mux *http.ServeMux) {
	if s.caveats == nil {
		return
	}
	mux.HandleFunc("GET /v1/caveats", s.auth(func(w http.ResponseWriter, _ *http.Request) {
		out := s.caveats()
		if out.Node == nil {
			out.Node = []apitypes.CaveatJSON{}
		}
		if out.Agents == nil {
			out.Agents = []apitypes.AgentCaveatsJSON{}
		}
		writeJSON(w, http.StatusOK, out)
	}))
}
