package local

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// StandingAPI is the operator's control of the standing bindings while the node
// runs. Only an agent the operator may reach can be bound, unbound or listed.
type StandingAPI interface {
	// Bindings lists the standing bindings, of one agent when agent is not empty.
	Bindings(ctx context.Context, agent string) (apitypes.StandingListJSON, error)
	// Bind sets a binding and returns it as it was set, defaults filled in.
	Bind(ctx context.Context, b apitypes.StandingJSON) (apitypes.StandingJSON, error)
	// Unbind removes a binding set while the node runs.
	Unbind(ctx context.Context, b apitypes.StandingJSON) (apitypes.StandingJSON, error)
}

// WithStanding serves the standing-binding routes.
func WithStanding(a StandingAPI) Option { return func(s *Server) { s.standing = a } }

func (s *Server) registerStanding(mux *http.ServeMux) {
	if s.standing == nil {
		return
	}
	mux.HandleFunc("GET /v1/bindings", s.auth(s.listStanding))
	mux.HandleFunc("POST /v1/bindings", s.auth(s.addStanding))
	mux.HandleFunc("DELETE /v1/bindings", s.auth(s.removeStanding))
}

func (s *Server) listStanding(w http.ResponseWriter, r *http.Request) {
	out, err := s.standing.Bindings(r.Context(), r.URL.Query().Get("agent"))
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
	out, err := s.standing.Bind(r.Context(), b)
	if err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) removeStanding(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	out, err := s.standing.Unbind(r.Context(), apitypes.StandingJSON{Agent: q.Get("agent"), Stream: q.Get("stream"), To: q.Get("to")})
	if err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// StandingBindings lists the standing bindings, of one agent when agent is not empty.
func (c *Client) StandingBindings(ctx context.Context, agent string) (apitypes.StandingListJSON, error) {
	path := "/v1/bindings"
	if agent != "" {
		path += "?agent=" + url.QueryEscape(agent)
	}
	var out apitypes.StandingListJSON
	err := c.do(ctx, http.MethodGet, path, nil, http.StatusOK, &out)
	return out, err
}

// BindStanding sets a standing binding.
func (c *Client) BindStanding(ctx context.Context, b apitypes.StandingJSON) (apitypes.StandingJSON, error) {
	var out apitypes.StandingJSON
	err := c.do(ctx, http.MethodPost, "/v1/bindings", b, http.StatusOK, &out)
	return out, err
}

// UnbindStanding removes a standing binding set while the node runs.
func (c *Client) UnbindStanding(ctx context.Context, b apitypes.StandingJSON) (apitypes.StandingJSON, error) {
	q := url.Values{"agent": {b.Agent}, "to": {b.To}}
	if b.Stream != "" {
		q.Set("stream", b.Stream)
	}
	var out apitypes.StandingJSON
	err := c.do(ctx, http.MethodDelete, "/v1/bindings?"+q.Encode(), nil, http.StatusOK, &out)
	return out, err
}
