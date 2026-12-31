package local

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// ProfilesAPI reads the node's profiles, the templates every agent is started
// from (ADR-0146). They are read here, not written.
type ProfilesAPI interface {
	// Templates lists the templates.
	Templates() ([]apitypes.TemplateJSON, error)
	// Template reads one template with its text.
	Template(name string) (apitypes.TemplateFileJSON, error)
}

// WithProfiles serves the node's templates at /v1/templates.
func WithProfiles(p ProfilesAPI) Option { return func(s *Server) { s.profiles = p } }

func (s *Server) registerProfiles(mux *http.ServeMux) {
	if s.profiles == nil {
		return
	}
	listProfiles := s.auth(func(w http.ResponseWriter, _ *http.Request) {
		list, err := s.profiles.Templates()
		if err != nil {
			writeError(w, profileStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, list)
	})
	mux.HandleFunc("GET /v1/templates", listProfiles)
	mux.HandleFunc("GET /v1/profile-files", listProfiles)
	getProfile := s.auth(func(w http.ResponseWriter, r *http.Request) {
		t, err := s.profiles.Template(r.PathValue("name"))
		if err != nil {
			writeError(w, profileStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, t)
	})
	mux.HandleFunc("GET /v1/templates/{name}", getProfile)
	mux.HandleFunc("GET /v1/profile-files/{name}", getProfile)
}

func profileStatus(err error) int {
	if errors.Is(err, apitypes.ErrNotFound) {
		return http.StatusNotFound
	}
	return http.StatusInternalServerError
}

// Templates lists the node's templates.
func (c *Client) Templates(ctx context.Context) ([]apitypes.TemplateJSON, error) {
	var out []apitypes.TemplateJSON
	err := c.do(ctx, http.MethodGet, "/v1/templates", nil, http.StatusOK, &out)
	return out, err
}

// Template reads one template with its text.
func (c *Client) Template(ctx context.Context, name string) (apitypes.TemplateFileJSON, error) {
	var out apitypes.TemplateFileJSON
	err := c.do(ctx, http.MethodGet, "/v1/templates/"+url.PathEscape(name), nil, http.StatusOK, &out)
	return out, err
}
