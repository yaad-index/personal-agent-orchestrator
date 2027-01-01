package adminapi

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/reach"
)

// AgentModer reads and sets an agent's permission mode (agentops.Service), which
// decides that only the admin does: the routes call it as the admin.
type AgentModer interface {
	AgentMode(ctx context.Context, by reach.Caller, name string) (apitypes.AgentModeJSON, error)
	SetAgentMode(ctx context.Context, by reach.Caller, name, mode string) (apitypes.AgentModeJSON, error)
}

// WithAgentMode serves the routes that read and set an agent's mode.
func WithAgentMode(a AgentModer) Option { return func(s *Server) { s.agentMode = a } }

func (s *Server) registerAgentMode(mux routeRegistrar) {
	if s.agentMode == nil {
		return
	}
	mux.HandleFunc("GET /v1/agents/{name}/mode", s.auth(func(w http.ResponseWriter, r *http.Request) {
		m, err := s.agentMode.AgentMode(r.Context(), reach.Admin, r.PathValue("name"))
		if err != nil {
			writeError(w, tempStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, m)
	}))
	mux.HandleFunc("PUT /v1/agents/{name}/mode", s.auth(func(w http.ResponseWriter, r *http.Request) {
		var req apitypes.ModeChangeJSON
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "bad request body")
			return
		}
		m, err := s.agentMode.SetAgentMode(r.Context(), reach.Admin, r.PathValue("name"), req.Mode)
		if err != nil {
			writeError(w, tempStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, m)
	}))
}
