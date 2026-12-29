package local

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
)

// AgentTagger changes the tags an agent carries while it runs (ADR-0068 point
// 7). It is the operator's act alone: the bearer token identifies only the
// operator, and no agent reaches this surface, so no agent changes its own.
type AgentTagger interface {
	ChangeAgentTags(ctx context.Context, name string, change TagChangeJSON) (AgentTagsJSON, error)
}

// AgentTagsJSON is what an agent carries after a change of its tags, and a
// line for each change to its mounts that waits for its next restart
// (ADR-0144).
type AgentTagsJSON struct {
	Tags   []string `json:"tags"`
	Mounts []string `json:"mounts,omitempty"`
}

// WithAgentTags serves the route that changes an agent's tags.
func WithAgentTags(a AgentTagger) Option { return func(s *Server) { s.agentTags = a } }

func (s *Server) registerAgentTags(mux *http.ServeMux) {
	if s.agentTags == nil {
		return
	}
	mux.HandleFunc("PATCH /v1/agents/{name}/tags", s.auth(func(w http.ResponseWriter, r *http.Request) {
		var req TagChangeJSON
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

// ChangeAgentTags changes the tags an agent carries and returns them, with
// the changes to its mounts that wait for its next restart.
func (c *Client) ChangeAgentTags(ctx context.Context, name string, change TagChangeJSON) (AgentTagsJSON, error) {
	var out AgentTagsJSON
	err := c.do(ctx, http.MethodPatch, "/v1/agents/"+url.PathEscape(name)+"/tags", change, http.StatusOK, &out)
	return out, err
}
