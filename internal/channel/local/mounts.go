package local

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// Mounts shows and cleans up the folders tags mount into agents (ADR-0144).
type Mounts interface {
	Mounts(agent string) apitypes.MountsJSON
	// CleanMounts removes those of approved that are still leftovers.
	CleanMounts(approved []apitypes.LeftoverJSON) (apitypes.MountCleanJSON, error)
}

// WithMounts serves the routes that list and clean up mounts.
func WithMounts(m Mounts) Option { return func(s *Server) { s.mountsView = m } }

func (s *Server) registerMounts(mux *http.ServeMux) {
	if s.mountsView == nil {
		return
	}
	mux.HandleFunc("GET /v1/mounts", s.auth(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.mountsView.Mounts(r.URL.Query().Get("agent")))
	}))
	mux.HandleFunc("POST /v1/mounts/clean", s.auth(func(w http.ResponseWriter, r *http.Request) {
		var req apitypes.MountCleanRequestJSON
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "bad request body")
			return
		}
		out, err := s.mountsView.CleanMounts(req.Leftovers)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, out)
	}))
}

// Mounts lists the mounts; agent, when set, keeps to that agent's.
func (c *Client) Mounts(ctx context.Context, agent string) (apitypes.MountsJSON, error) {
	var out apitypes.MountsJSON
	path := "/v1/mounts"
	if agent != "" {
		path += "?agent=" + url.QueryEscape(agent)
	}
	err := c.do(ctx, http.MethodGet, path, nil, http.StatusOK, &out)
	return out, err
}

// CleanMounts removes the leftovers mounts left behind, those of approved,
// the list the operator was shown, that still are leftovers.
func (c *Client) CleanMounts(ctx context.Context, approved []apitypes.LeftoverJSON) (apitypes.MountCleanJSON, error) {
	var out apitypes.MountCleanJSON
	err := c.do(ctx, http.MethodPost, "/v1/mounts/clean", apitypes.MountCleanRequestJSON{Leftovers: approved}, http.StatusOK, &out)
	return out, err
}
