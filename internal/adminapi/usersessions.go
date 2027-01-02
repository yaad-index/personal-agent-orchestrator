package adminapi

import (
	"net/http"

	"github.com/yaad-index/personal-agent-orchestrator/internal/webauth"
)

// WithUserSessions lets the admin see and end people's sign-ins to the user
// UI (ADR-0162), which are kept apart from the admin UI's.
func WithUserSessions(s *webauth.Sessions) Option {
	return func(srv *Server) { srv.userSessions = s }
}

func (s *Server) registerUserSessions(mux routeRegistrar) {
	if s.userSessions == nil {
		return
	}
	mux.HandleFunc("GET /v1/identity/sessions", s.auth(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, s.userSessions.List())
	}))
	mux.HandleFunc("DELETE /v1/identity/sessions/{id}", s.auth(func(w http.ResponseWriter, r *http.Request) {
		if !s.userSessions.Revoke(r.PathValue("id")) {
			writeError(w, http.StatusNotFound, "no such session")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("DELETE /v1/identity/subjects/{name}/sessions", s.auth(func(w http.ResponseWriter, r *http.Request) {
		s.userSessions.RevokeSubject(r.PathValue("name"))
		w.WriteHeader(http.StatusNoContent)
	}))
}
