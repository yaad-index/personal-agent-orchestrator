package local

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// DefaultsAPI is the operator's control of the channels' default agents, changed
// while the node runs.
type DefaultsAPI interface {
	Defaults(ctx context.Context) (apitypes.DefaultsJSON, error)
	Assign(ctx context.Context, channel, agent string, mirror bool) (apitypes.DefaultChangeJSON, error)
	ClearDefault(ctx context.Context, channel string) (apitypes.DefaultChangeJSON, error)
}

// WithDefaults serves the default-agent routes.
func WithDefaults(a DefaultsAPI) Option { return func(s *Server) { s.defaults = a } }

func (s *Server) registerDefaults(mux *http.ServeMux) {
	if s.defaults == nil {
		return
	}
	mux.HandleFunc("GET /v1/channels/defaults", s.auth(s.listDefaults))
	mux.HandleFunc("PUT /v1/channels/{channel}/default", s.auth(s.setDefault))
	mux.HandleFunc("DELETE /v1/channels/{channel}/default", s.auth(s.clearDefault))
}

func (s *Server) listDefaults(w http.ResponseWriter, r *http.Request) {
	out, err := s.defaults.Defaults(r.Context())
	if err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	if out.Defaults == nil {
		out.Defaults = []apitypes.DefaultJSON{}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) setDefault(w http.ResponseWriter, r *http.Request) {
	var req apitypes.DefaultJSON
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil || req.Agent == "" {
		writeError(w, http.StatusBadRequest, "a default request names an agent")
		return
	}
	out, err := s.defaults.Assign(r.Context(), r.PathValue("channel"), req.Agent, req.Mirror)
	if err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) clearDefault(w http.ResponseWriter, r *http.Request) {
	out, err := s.defaults.ClearDefault(r.Context(), r.PathValue("channel"))
	if err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// Defaults lists every channel's default agent.
func (c *Client) Defaults(ctx context.Context) (apitypes.DefaultsJSON, error) {
	var out apitypes.DefaultsJSON
	err := c.do(ctx, http.MethodGet, "/v1/channels/defaults", nil, http.StatusOK, &out)
	return out, err
}

// SetDefault makes agent the channel's default agent.
func (c *Client) SetDefault(ctx context.Context, channel, agent string) (apitypes.DefaultChangeJSON, error) {
	var out apitypes.DefaultChangeJSON
	err := c.do(ctx, http.MethodPut, "/v1/channels/"+url.PathEscape(channel)+"/default", apitypes.DefaultJSON{Agent: agent}, http.StatusOK, &out)
	return out, err
}

// ClearDefault removes the channel's default agent.
func (c *Client) ClearDefault(ctx context.Context, channel string) (apitypes.DefaultChangeJSON, error) {
	var out apitypes.DefaultChangeJSON
	err := c.do(ctx, http.MethodDelete, "/v1/channels/"+url.PathEscape(channel)+"/default", nil, http.StatusOK, &out)
	return out, err
}
