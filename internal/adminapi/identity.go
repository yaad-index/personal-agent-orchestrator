package adminapi

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// IdentityAPI is the operator's view of who the humans are and which sender ids
// are theirs (ADR-0019). Only the operator, the one caller the bearer token
// identifies, reaches it. An error wraps ErrNotFound, ErrConflict or
// ErrBadRequest for the status it should have.
type IdentityAPI interface {
	AddSubject(ctx context.Context, name string) error
	RemoveSubject(ctx context.Context, name string) error
	// SetOperator flags a subject as a human acting as the operator, or clears
	// the flag (ADR-0022). Only this surface sets it.
	SetOperator(ctx context.Context, name string, on bool) error
	// SetPermission sets the subject's permission channel, one of its own
	// channels, or with "" its private conversation (ADR-0058 point 6).
	SetPermission(ctx context.Context, name, channel string) error
	SetChannel(ctx context.Context, name, purpose, channel string) error
	// SetChatLevel sets the least level of pao's notices the subject's chat
	// shows (ADR-0148): info, warn or error.
	SetChatLevel(ctx context.Context, name, level string) error
	// ChangeTags changes the tags a subject carries and returns them
	// (ADR-0068 point 7). Only this surface changes them.
	ChangeTags(ctx context.Context, name string, change apitypes.TagChangeJSON) ([]string, error)
	// SetSkills sets the subject's own skills source, or with "" removes it
	// (ADR-0070 point 1). Only this surface sets it.
	SetSkills(ctx context.Context, name, dir string) error
	Subjects(ctx context.Context) ([]apitypes.SubjectJSON, error)
	Bind(ctx context.Context, b apitypes.BindingJSON) error
	Revoke(ctx context.Context, channel, sender string) error
	Bindings(ctx context.Context, subject string) ([]apitypes.BindingJSON, error)
	// Invite issues a single-use invitation for a subject (ADR-0020 point 1);
	// ttl 0 means the default.
	Invite(ctx context.Context, subject string, ttl time.Duration) (apitypes.InvitationJSON, error)
	Invitations(ctx context.Context) ([]apitypes.InvitationJSON, error)
	RevokeInvitation(ctx context.Context, id string) error
}

// WithIdentity serves the identity routes.
func WithIdentity(a IdentityAPI) Option { return func(s *Server) { s.identity = a } }

func (s *Server) registerIdentity(mux *http.ServeMux) {
	if s.identity == nil {
		return
	}
	mux.HandleFunc("GET /v1/identity/subjects", s.auth(s.listSubjects))
	mux.HandleFunc("POST /v1/identity/subjects", s.auth(s.addSubject))
	mux.HandleFunc("DELETE /v1/identity/subjects/{name}", s.auth(s.removeSubject))
	mux.HandleFunc("PUT /v1/identity/subjects/{name}/operator", s.auth(s.setOperator))
	mux.HandleFunc("PUT /v1/identity/subjects/{name}/permission", s.auth(s.setPermission))
	mux.HandleFunc("PUT /v1/identity/subjects/{name}/channels/{purpose}", s.auth(s.setChannel))
	mux.HandleFunc("PUT /v1/identity/subjects/{name}/chat-level", s.auth(s.setChatLevel))
	mux.HandleFunc("PATCH /v1/identity/subjects/{name}/tags", s.auth(s.changeSubjectTags))
	mux.HandleFunc("PUT /v1/identity/subjects/{name}/skills", s.auth(s.setSkills))
	mux.HandleFunc("GET /v1/identity/bindings", s.auth(s.listBindings))
	mux.HandleFunc("POST /v1/identity/bindings", s.auth(s.bind))
	// The sender id is opaque and may hold a slash, so it travels in the query.
	mux.HandleFunc("DELETE /v1/identity/bindings", s.auth(s.revoke))
	mux.HandleFunc("POST /v1/identity/invitations", s.auth(s.invite))
	mux.HandleFunc("GET /v1/identity/invitations", s.auth(s.listInvitations))
	mux.HandleFunc("DELETE /v1/identity/invitations/{id}", s.auth(s.revokeInvitation))
}

func (s *Server) listSubjects(w http.ResponseWriter, r *http.Request) {
	out, err := s.identity.Subjects(r.Context())
	if err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	if out == nil {
		out = []apitypes.SubjectJSON{}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) addSubject(w http.ResponseWriter, r *http.Request) {
	var req apitypes.SubjectJSON
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad request body")
		return
	}
	if err := s.identity.AddSubject(r.Context(), req.Name); err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) removeSubject(w http.ResponseWriter, r *http.Request) {
	if err := s.identity.RemoveSubject(r.Context(), r.PathValue("name")); err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) setOperator(w http.ResponseWriter, r *http.Request) {
	var req apitypes.OperatorRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad request body")
		return
	}
	if err := s.identity.SetOperator(r.Context(), r.PathValue("name"), req.Operator); err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) setChannel(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Channel *string `json:"channel"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil || req.Channel == nil {
		writeError(w, http.StatusBadRequest, "channel required")
		return
	}
	if err := s.identity.SetChannel(r.Context(), r.PathValue("name"), r.PathValue("purpose"), *req.Channel); err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) setChatLevel(w http.ResponseWriter, r *http.Request) {
	var req apitypes.ChatLevelJSON
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad request body")
		return
	}
	if err := s.identity.SetChatLevel(r.Context(), r.PathValue("name"), req.Level); err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) setPermission(w http.ResponseWriter, r *http.Request) {
	var req apitypes.PermissionRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad request body")
		return
	}
	if err := s.identity.SetPermission(r.Context(), r.PathValue("name"), req.Channel); err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) setSkills(w http.ResponseWriter, r *http.Request) {
	var req apitypes.SkillsSourceJSON
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad request body")
		return
	}
	if err := s.identity.SetSkills(r.Context(), r.PathValue("name"), req.Skills); err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) changeSubjectTags(w http.ResponseWriter, r *http.Request) {
	var req apitypes.TagChangeJSON
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad request body")
		return
	}
	tags, err := s.identity.ChangeTags(r.Context(), r.PathValue("name"), req)
	if err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	if tags == nil {
		tags = []string{}
	}
	writeJSON(w, http.StatusOK, apitypes.TagsJSON{Tags: tags})
}

func (s *Server) listBindings(w http.ResponseWriter, r *http.Request) {
	out, err := s.identity.Bindings(r.Context(), r.URL.Query().Get("subject"))
	if err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	if out == nil {
		out = []apitypes.BindingJSON{}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) bind(w http.ResponseWriter, r *http.Request) {
	var req apitypes.BindingJSON
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad request body")
		return
	}
	if err := s.identity.Bind(r.Context(), req); err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) revoke(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if err := s.identity.Revoke(r.Context(), q.Get("channel"), q.Get("sender")); err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) invite(w http.ResponseWriter, r *http.Request) {
	var req apitypes.InviteRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil || req.TTLSeconds < 0 {
		writeError(w, http.StatusBadRequest, "bad request body")
		return
	}
	inv, err := s.identity.Invite(r.Context(), req.Subject, time.Duration(req.TTLSeconds)*time.Second)
	if err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, inv)
}

func (s *Server) listInvitations(w http.ResponseWriter, r *http.Request) {
	out, err := s.identity.Invitations(r.Context())
	if err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	if out == nil {
		out = []apitypes.InvitationJSON{}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) revokeInvitation(w http.ResponseWriter, r *http.Request) {
	if err := s.identity.RevokeInvitation(r.Context(), r.PathValue("id")); err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
