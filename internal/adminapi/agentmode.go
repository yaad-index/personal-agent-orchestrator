package adminapi

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// AgentModer reads and sets an agent's permission mode. Setting it is the
// operator's act alone: the bearer token identifies only the operator, and no
// agent reaches this surface, so no agent sets its own.
type AgentModer interface {
	AgentMode(ctx context.Context, name string) (apitypes.AgentModeJSON, error)
	SetAgentMode(ctx context.Context, name, mode string) (apitypes.AgentModeJSON, error)
}

// WithAgentMode serves the routes that read and set an agent's mode.
func WithAgentMode(a AgentModer) Option { return func(s *Server) { s.agentMode = a } }

func (s *Server) registerAgentMode(mux routeRegistrar) {
	if s.agentMode == nil {
		return
	}
	mux.HandleFunc("GET /v1/agents/{name}/mode", s.auth(func(w http.ResponseWriter, r *http.Request) {
		m, err := s.agentMode.AgentMode(r.Context(), r.PathValue("name"))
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
		m, err := s.agentMode.SetAgentMode(r.Context(), r.PathValue("name"), req.Mode)
		if err != nil {
			writeError(w, tempStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, m)
	}))
}
