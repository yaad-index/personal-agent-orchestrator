package adminapi

import (
	"context"
	"net/http"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// ConfigSyncAPI syncs a git-sourced configuration folder from the management
// UI, as `pao config sync` does from the command line.
type ConfigSyncAPI interface {
	// State says whether the folder is git-sourced and where it stands.
	State(ctx context.Context) apitypes.ConfigSyncStateJSON
	// Sync fetches, validates and fast-forwards the folder, then reloads the
	// node. An error is a refused sync and says why; the sync may have pushed
	// the folder's own commits before it stopped.
	Sync(ctx context.Context) (apitypes.ConfigSyncJSON, error)
}

// WithConfigSync serves GET and POST /v1/config/sync.
func WithConfigSync(a ConfigSyncAPI) Option { return func(s *Server) { s.configSync = a } }

func (s *Server) registerConfigSync(mux routeRegistrar) {
	if s.configSync == nil {
		return
	}
	mux.HandleFunc("GET /v1/config/sync", s.auth(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.configSync.State(r.Context()))
	}))
	mux.HandleFunc("POST /v1/config/sync", s.auth(s.postConfigSync))
}

func (s *Server) postConfigSync(w http.ResponseWriter, r *http.Request) {
	out, err := s.configSync.Sync(r.Context())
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
	if out.RestartOnly == nil {
		out.RestartOnly = []string{}
	}
	writeJSON(w, http.StatusOK, out)
}
