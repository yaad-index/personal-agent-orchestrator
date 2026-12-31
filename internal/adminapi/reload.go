package adminapi

import (
	"context"
	"net/http"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// ReloadAPI reads the node's configuration again and puts it in effect, whole
// or not at all (ADR-0120). An error means nothing changed, and says why.
type ReloadAPI interface {
	Reload(ctx context.Context) (apitypes.ReloadJSON, error)
}

// WithReload serves POST /v1/reload.
func WithReload(a ReloadAPI) Option { return func(s *Server) { s.reload = a } }

func (s *Server) registerReload(mux routeRegistrar) {
	if s.reload == nil {
		return
	}
	mux.HandleFunc("POST /v1/reload", s.auth(s.postReload))
}

func (s *Server) postReload(w http.ResponseWriter, r *http.Request) {
	out, err := s.reload.Reload(r.Context())
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if out.Applied == nil {
		out.Applied = []string{}
	}
	if out.Notes == nil {
		out.Notes = []string{}
	}
	writeJSON(w, http.StatusOK, out)
}
