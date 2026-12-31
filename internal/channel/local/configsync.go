package local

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

func (s *Server) registerConfigSync(mux *http.ServeMux) {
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

// ConfigSyncState reads whether the node's configuration folder is git-sourced.
func (c *Client) ConfigSyncState(ctx context.Context) (apitypes.ConfigSyncStateJSON, error) {
	var out apitypes.ConfigSyncStateJSON
	err := c.do(ctx, http.MethodGet, "/v1/config/sync", nil, http.StatusOK, &out)
	return out, err
}

// ConfigSync asks the node to sync its configuration folder.
func (c *Client) ConfigSync(ctx context.Context) (apitypes.ConfigSyncJSON, error) {
	var out apitypes.ConfigSyncJSON
	err := c.do(ctx, http.MethodPost, "/v1/config/sync", nil, http.StatusOK, &out)
	return out, err
}
