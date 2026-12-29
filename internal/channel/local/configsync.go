package local

import (
	"context"
	"net/http"
)

// ConfigSyncStateJSON says whether the node's configuration folder is a git
// working tree it can sync (ADR-0135), and where it stands.
type ConfigSyncStateJSON struct {
	// Git says the folder is git-sourced; the rest is empty when it is not.
	Git bool `json:"git"`
	// Commit is the commit checked out.
	Commit string `json:"commit,omitempty"`
	// Branch is the branch checked out; empty when a rollback pinned the
	// folder to a commit.
	Branch string `json:"branch,omitempty"`
}

// ConfigSyncJSON is what a sync did: the commits the folder moved from and to,
// and what the node's reload made of the move.
type ConfigSyncJSON struct {
	// Previous is the commit the folder was at.
	Previous string `json:"previous"`
	// Current is the commit it is at now.
	Current string `json:"current"`
	// Changed says the folder moved; false is "already up to date".
	Changed bool `json:"changed"`
	// Branch is the branch followed.
	Branch string `json:"branch"`
	// Pushed says the folder's own commits the remote lacked were pushed
	// first.
	Pushed bool `json:"pushed"`
	// Applied are the settings the reload put in effect.
	Applied []string `json:"applied"`
	// Notes are what the configuration's check says beside it.
	Notes []string `json:"notes"`
	// RestartOnly are the changed settings only a restart puts in effect.
	// When there are any the node did not reload: it keeps its last
	// configuration until it restarts.
	RestartOnly []string `json:"restart_only"`
	// ReloadError says why the folder moved but the node did not reload; it
	// keeps its last good configuration.
	ReloadError string `json:"reload_error,omitempty"`
}

// ConfigSyncAPI syncs a git-sourced configuration folder from the management
// UI, as `pao config sync` does from the command line.
type ConfigSyncAPI interface {
	// State says whether the folder is git-sourced and where it stands.
	State(ctx context.Context) ConfigSyncStateJSON
	// Sync fetches, validates and fast-forwards the folder, then reloads the
	// node. An error is a refused sync and says why; the sync may have pushed
	// the folder's own commits before it stopped.
	Sync(ctx context.Context) (ConfigSyncJSON, error)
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
func (c *Client) ConfigSyncState(ctx context.Context) (ConfigSyncStateJSON, error) {
	var out ConfigSyncStateJSON
	err := c.do(ctx, http.MethodGet, "/v1/config/sync", nil, http.StatusOK, &out)
	return out, err
}

// ConfigSync asks the node to sync its configuration folder.
func (c *Client) ConfigSync(ctx context.Context) (ConfigSyncJSON, error) {
	var out ConfigSyncJSON
	err := c.do(ctx, http.MethodPost, "/v1/config/sync", nil, http.StatusOK, &out)
	return out, err
}
