package local

import (
	"context"
	"encoding/json"
	"net/http"
)

// UpdateStatus is local until the operator explicitly checks for a release.
type UpdateStatus struct {
	Version     string `json:"version"`
	Auto        bool   `json:"auto"`
	Pin         string `json:"pin,omitempty"`
	Unavailable string `json:"unavailable,omitempty"`
	Latest      string `json:"latest,omitempty"`
	Newer       bool   `json:"newer"`
}

type NodeUpdates interface {
	Status() UpdateStatus
	Check(context.Context) (UpdateStatus, error)
	Install(context.Context, string) error
}

func WithNodeUpdates(u NodeUpdates) Option { return func(s *Server) { s.updates = u } }

func (s *Server) registerUpdates(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/node/update", s.auth(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, s.updates.Status())
	}))
	mux.HandleFunc("POST /v1/node/update/check", s.auth(func(w http.ResponseWriter, r *http.Request) {
		status, err := s.updates.Check(r.Context())
		if err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, status)
	}))
	mux.HandleFunc("POST /v1/node/update/install", s.auth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Tag string `json:"tag"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil || req.Tag == "" {
			writeError(w, http.StatusBadRequest, "release tag required")
			return
		}
		if s.restartCheck != nil {
			if err := s.restartCheck(); err != nil {
				writeError(w, http.StatusConflict, err.Error())
				return
			}
		}
		if err := s.updates.Install(r.Context(), req.Tag); err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}))
}
