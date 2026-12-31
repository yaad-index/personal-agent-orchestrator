package adminapi

import (
	"net/http"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// WithLaunchProfile serves one profile at GET /v1/launch-profiles/{name}. get returns an
// error wrapping ErrNotFound for a profile the node does not have.
func WithLaunchProfile(get func(name string) (apitypes.LaunchProfileDetailJSON, error)) Option {
	return func(s *Server) { s.launchProfile = get }
}

func (s *Server) registerLaunchProfile(mux *http.ServeMux) {
	if s.launchProfile == nil {
		return
	}
	mux.HandleFunc("GET /v1/launch-profiles/{name}", s.auth(func(w http.ResponseWriter, r *http.Request) {
		v, err := s.launchProfile(r.PathValue("name"))
		if err != nil {
			writeError(w, profileStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, v)
	}))
}
