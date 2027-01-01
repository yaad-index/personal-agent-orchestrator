package adminapi

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// AgentTagger changes the tags an agent carries while it runs (ADR-0068 point
// 7). It is the operator's act alone: the bearer token identifies only the
// operator, and no agent reaches this surface, so no agent changes its own.
type AgentTagger interface {
	ChangeAgentTags(ctx context.Context, name string, change apitypes.TagChangeJSON) (apitypes.AgentTagsJSON, error)
}

// WithAgentTags serves the route that changes an agent's tags.
func WithAgentTags(a AgentTagger) Option { return func(s *Server) { s.agentTags = a } }

func (s *Server) registerAgentTags(mux routeRegistrar) {
	if s.agentTags == nil {
		return
	}
	mux.HandleFunc("PATCH /v1/agents/{name}/tags", s.auth(func(w http.ResponseWriter, r *http.Request) {
		var req apitypes.TagChangeJSON
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "bad request body")
			return
		}
		out, err := s.agentTags.ChangeAgentTags(r.Context(), r.PathValue("name"), req)
		if err != nil {
			writeError(w, tempStatus(err), err.Error())
			return
		}
		if out.Tags == nil {
			out.Tags = []string{}
		}
		writeJSON(w, http.StatusOK, out)
	}))
}
