package adminapi

import (
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"path"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/harvest"
)

// TempAPI is the operator's surface for starting and ending agents. The server calls it on
// behalf of the operator, the only caller the bearer token identifies.
type TempAPI interface {
	// Spawn returns the agent's name; on ErrNotReady it still returns the name.
	Spawn(ctx context.Context, who access.Subject, req apitypes.SpawnRequestJSON) (string, error)
	// Kill ends an agent, harvesting it first unless noCollect.
	Kill(ctx context.Context, who access.Subject, name string, noCollect bool) (apitypes.KillJSON, error)
	// Collect harvests a stopped agent the operator launched without ending
	// it (ADR-0121 point 3).
	Collect(ctx context.Context, who access.Subject, name string) (harvest.Manifest, error)
	Agents(access.Subject) []apitypes.AgentJSON
	// Left lists the agents a restart left behind on this node.
	Left(ctx context.Context, who access.Subject) ([]apitypes.LeftJSON, error)
	Harvests(ctx context.Context, who access.Subject) ([]harvest.Manifest, error)
	// Lineage lists this node's harvests of agents spawned from profile,
	// newest first: what a launch from it may be seeded from (ADR-0089).
	Lineage(ctx context.Context, who access.Subject, profile string) ([]harvest.Manifest, error)
	Harvest(ctx context.Context, who access.Subject, id string) (harvest.Manifest, error)
	HarvestFile(ctx context.Context, who access.Subject, id, path string) ([]byte, error)
	DeleteHarvest(ctx context.Context, who access.Subject, id string) error
}

// WithTemp serves the routes that start and end agents.
func WithTemp(t TempAPI) Option { return func(s *Server) { s.temp = t } }

func (s *Server) registerTemp(mux routeRegistrar) {
	if s.temp == nil {
		return
	}
	mux.HandleFunc("POST /v1/temp", s.auth(s.spawn))
	mux.HandleFunc("GET /v1/temp", s.auth(s.listTemp))
	mux.HandleFunc("DELETE /v1/temp/{name}", s.auth(s.killTemp))
	mux.HandleFunc("POST /v1/temp/{name}/collect", s.auth(s.collectTemp))
	mux.HandleFunc("GET /v1/temp/left", s.auth(s.listLeft))
	mux.HandleFunc("GET /v1/harvests", s.auth(s.listHarvests))
	mux.HandleFunc("GET /v1/launch-profiles/{name}/harvests", s.auth(s.listLineage))
	mux.HandleFunc("GET /v1/harvests/{id}", s.auth(s.getHarvest))
	mux.HandleFunc("GET /v1/harvests/{id}/file", s.auth(s.getHarvestFile))
	mux.HandleFunc("DELETE /v1/harvests/{id}", s.auth(s.deleteHarvest))
}

func tempStatus(err error) int {
	switch {
	case errors.Is(err, apitypes.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, apitypes.ErrConflict):
		return http.StatusConflict
	case errors.Is(err, apitypes.ErrBadRequest):
		return http.StatusBadRequest
	case errors.Is(err, apitypes.ErrForbidden):
		return http.StatusForbidden
	case errors.Is(err, apitypes.ErrNotReady):
		return http.StatusBadGateway
	case errors.Is(err, apitypes.ErrBusy):
		return http.StatusTooManyRequests
	default:
		return http.StatusInternalServerError
	}
}

func (s *Server) spawn(w http.ResponseWriter, r *http.Request) {
	var req apitypes.SpawnRequestJSON
	// An old client naming a destination node must never start the agent here.
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad spawn request: "+err.Error())
		return
	}
	if req.Profile == "" {
		writeError(w, http.StatusBadRequest, "a spawn request names a profile")
		return
	}
	name, err := s.temp.Spawn(r.Context(), access.Operator, req)
	if err != nil {
		if name != "" {
			// Created but not ready: the caller needs the name to inspect or kill it.
			writeJSON(w, tempStatus(err), map[string]string{"error": err.Error(), "name": name})
			return
		}
		writeError(w, tempStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, apitypes.SpawnJSON{Name: name})
}

func (s *Server) listTemp(w http.ResponseWriter, _ *http.Request) {
	agents := s.temp.Agents(access.Operator)
	if agents == nil {
		agents = []apitypes.AgentJSON{}
	}
	writeJSON(w, http.StatusOK, agents)
}

func (s *Server) listLeft(w http.ResponseWriter, r *http.Request) {
	left, err := s.temp.Left(r.Context(), access.Operator)
	if err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	if left == nil {
		left = []apitypes.LeftJSON{}
	}
	writeJSON(w, http.StatusOK, left)
}

func (s *Server) killTemp(w http.ResponseWriter, r *http.Request) {
	var noCollect bool
	switch r.URL.Query().Get("collect") {
	case "", "true":
	case "false":
		noCollect = true
	default:
		writeError(w, http.StatusBadRequest, "collect is true or false")
		return
	}
	res, err := s.temp.Kill(r.Context(), access.Operator, r.PathValue("name"), noCollect)
	if err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) collectTemp(w http.ResponseWriter, r *http.Request) {
	m, err := s.temp.Collect(r.Context(), access.Operator, r.PathValue("name"))
	if err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (s *Server) listHarvests(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Has("node") {
		writeError(w, http.StatusBadRequest, "harvests are local: omit node")
		return
	}
	hs, err := s.temp.Harvests(r.Context(), access.Operator)
	if err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	if hs == nil {
		hs = []harvest.Manifest{}
	}
	writeJSON(w, http.StatusOK, hs)
}

func (s *Server) listLineage(w http.ResponseWriter, r *http.Request) {
	hs, err := s.temp.Lineage(r.Context(), access.Operator, r.PathValue("name"))
	if err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	if hs == nil {
		hs = []harvest.Manifest{}
	}
	writeJSON(w, http.StatusOK, hs)
}

func (s *Server) getHarvest(w http.ResponseWriter, r *http.Request) {
	m, err := s.temp.Harvest(r.Context(), access.Operator, r.PathValue("id"))
	if err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (s *Server) getHarvestFile(w http.ResponseWriter, r *http.Request) {
	data, err := s.temp.HarvestFile(r.Context(), access.Operator, r.PathValue("id"), r.URL.Query().Get("path"))
	if err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	// A harvested file is the agent's content: it is downloaded, never shown in
	// the node's own origin, where a page could act with the operator's session.
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(r.URL.Query().Get("path"))}))
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	_, _ = w.Write(data)
}

func (s *Server) deleteHarvest(w http.ResponseWriter, r *http.Request) {
	if err := s.temp.DeleteHarvest(r.Context(), access.Operator, r.PathValue("id")); err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
