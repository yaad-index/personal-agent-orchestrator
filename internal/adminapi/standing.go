package adminapi

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/reach"
)

// StandingAPI is the operator's control of the standing bindings while the node
// runs (binds.Service). The feature decides what the caller reaches; the
// routes call it as the admin and check nothing themselves.
type StandingAPI interface {
	// Bindings lists the standing bindings, of one agent when agent is not empty.
	Bindings(ctx context.Context, by reach.Caller, agent string) (apitypes.StandingListJSON, error)
	// Bind sets a binding and returns it as it was set, defaults filled in.
	Bind(ctx context.Context, by reach.Caller, b apitypes.StandingJSON) (apitypes.StandingJSON, error)
	// Unbind removes a binding set while the node runs.
	Unbind(ctx context.Context, by reach.Caller, b apitypes.StandingJSON) (apitypes.StandingJSON, error)
}

// WithStanding serves the standing-binding routes.
func WithStanding(a StandingAPI) Option { return func(s *Server) { s.standing = a } }

func (s *Server) registerStanding(mux routeRegistrar) {
	if s.standing == nil {
		return
	}
	mux.HandleFunc("GET /v1/bindings", s.auth(s.listStanding))
	mux.HandleFunc("POST /v1/bindings", s.auth(s.addStanding))
	mux.HandleFunc("DELETE /v1/bindings", s.auth(s.removeStanding))
}

func (s *Server) listStanding(w http.ResponseWriter, r *http.Request) {
	out, err := s.standing.Bindings(r.Context(), reach.Admin, r.URL.Query().Get("agent"))
	if err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	if out.Bindings == nil {
		out.Bindings = []apitypes.StandingJSON{}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) addStanding(w http.ResponseWriter, r *http.Request) {
	var b apitypes.StandingJSON
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&b); err != nil {
		writeError(w, http.StatusBadRequest, "a binding names an agent and a destination")
		return
	}
	out, err := s.standing.Bind(r.Context(), reach.Admin, b)
	if err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) removeStanding(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	out, err := s.standing.Unbind(r.Context(), reach.Admin, apitypes.StandingJSON{Agent: q.Get("agent"), Stream: q.Get("stream"), To: q.Get("to")})
	if err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}
