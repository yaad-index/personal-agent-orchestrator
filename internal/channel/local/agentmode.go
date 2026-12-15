package local

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
)

// AgentModeJSON is an agent's permission mode (ADR-0094 point 6): the one
// set on the agent and the one in effect, which its tags may make narrower,
// or, with none set, decide.
type AgentModeJSON struct {
	// Set is the agent's own mode; empty for none, which is ask.
	Set string `json:"set"`
	// Mode is the mode in effect: the narrowest of Set and its tags' (point 5).
	Mode string `json:"mode"`
	// From are the tags the mode in effect is taken from where it is not the
	// agent's own; none where it is.
	From []string `json:"from,omitempty"`
	// Unconfined is set where Mode is auto or skip but the agent's session was not
	// started confined, so it is asked as in ask mode (ADR-0097 point 4).
	Unconfined bool `json:"unconfined,omitempty"`
}

// ModeChangeJSON sets an agent's mode: ask, auto, skip or plan.
type ModeChangeJSON struct {
	Mode string `json:"mode"`
}

// AgentModer reads and sets an agent's permission mode. Setting it is the
// operator's act alone: the bearer token identifies only the operator, and no
// agent reaches this surface, so no agent sets its own.
type AgentModer interface {
	AgentMode(ctx context.Context, name string) (AgentModeJSON, error)
	SetAgentMode(ctx context.Context, name, mode string) (AgentModeJSON, error)
}

// WithAgentMode serves the routes that read and set an agent's mode.
func WithAgentMode(a AgentModer) Option { return func(s *Server) { s.agentMode = a } }

func (s *Server) registerAgentMode(mux *http.ServeMux) {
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
		var req ModeChangeJSON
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

// AgentMode reads an agent's permission mode.
func (c *Client) AgentMode(ctx context.Context, name string) (AgentModeJSON, error) {
	var out AgentModeJSON
	err := c.do(ctx, http.MethodGet, "/v1/agents/"+url.PathEscape(name)+"/mode", nil, http.StatusOK, &out)
	return out, err
}

// SetAgentMode sets an agent's permission mode and returns it as it stands.
func (c *Client) SetAgentMode(ctx context.Context, name, mode string) (AgentModeJSON, error) {
	var out AgentModeJSON
	err := c.do(ctx, http.MethodPut, "/v1/agents/"+url.PathEscape(name)+"/mode", ModeChangeJSON{Mode: mode}, http.StatusOK, &out)
	return out, err
}
