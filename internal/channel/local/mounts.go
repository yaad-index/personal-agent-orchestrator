package local

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
)

// HeldMountJSON is a folder mounted in a running agent.
type HeldMountJSON struct {
	Agent  string   `json:"agent"`
	Tags   []string `json:"tags"`
	Folder string   `json:"folder"`
	// At is where in the agent's home it is, relative to the home; Path is
	// where that is.
	At   string `json:"at"`
	Path string `json:"path"`
	// Mode is "rw" or "ro".
	Mode string `json:"mode"`
}

// PendingMountJSON is a change to a running agent's mounts that waits for its
// next restart (ADR-0142).
type PendingMountJSON struct {
	Agent string `json:"agent"`
	// Kind is "add", "remove" or "mode".
	Kind    string   `json:"kind"`
	Tags    []string `json:"tags"`
	Folder  string   `json:"folder"`
	At      string   `json:"at"`
	Message string   `json:"message"`
}

// LeftoverJSON is something a mount left behind that no live agent owns.
type LeftoverJSON struct {
	// Kind is "mount point", "record" or "hold".
	Kind   string `json:"kind"`
	Agent  string `json:"agent"`
	Folder string `json:"folder,omitempty"`
	Path   string `json:"path,omitempty"`
}

// MountsJSON is every mount, the changes waiting and the leftovers.
type MountsJSON struct {
	Mounts    []HeldMountJSON    `json:"mounts"`
	Pending   []PendingMountJSON `json:"pending"`
	Leftovers []LeftoverJSON     `json:"leftovers"`
}

// MountCleanRequestJSON is the leftovers the operator was shown and approved
// removing: a clean removes only those, and only while each still is one.
type MountCleanRequestJSON struct {
	Leftovers []LeftoverJSON `json:"leftovers"`
}

// MountCleanJSON is what a clean removed, and why anything could not be.
type MountCleanJSON struct {
	Removed []LeftoverJSON `json:"removed"`
	Errors  []string       `json:"errors,omitempty"`
}

// Mounts shows and cleans up the folders tags mount into agents (ADR-0142).
type Mounts interface {
	Mounts(agent string) MountsJSON
	// CleanMounts removes those of approved that are still leftovers.
	CleanMounts(approved []LeftoverJSON) (MountCleanJSON, error)
}

// WithMounts serves the routes that list and clean up mounts.
func WithMounts(m Mounts) Option { return func(s *Server) { s.mountsView = m } }

func (s *Server) registerMounts(mux *http.ServeMux) {
	if s.mountsView == nil {
		return
	}
	mux.HandleFunc("GET /v1/mounts", s.auth(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.mountsView.Mounts(r.URL.Query().Get("agent")))
	}))
	mux.HandleFunc("POST /v1/mounts/clean", s.auth(func(w http.ResponseWriter, r *http.Request) {
		var req MountCleanRequestJSON
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "bad request body")
			return
		}
		out, err := s.mountsView.CleanMounts(req.Leftovers)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, out)
	}))
}

// Mounts lists the mounts; agent, when set, keeps to that agent's.
func (c *Client) Mounts(ctx context.Context, agent string) (MountsJSON, error) {
	var out MountsJSON
	path := "/v1/mounts"
	if agent != "" {
		path += "?agent=" + url.QueryEscape(agent)
	}
	err := c.do(ctx, http.MethodGet, path, nil, http.StatusOK, &out)
	return out, err
}

// CleanMounts removes the leftovers mounts left behind, those of approved,
// the list the operator was shown, that still are leftovers.
func (c *Client) CleanMounts(ctx context.Context, approved []LeftoverJSON) (MountCleanJSON, error) {
	var out MountCleanJSON
	err := c.do(ctx, http.MethodPost, "/v1/mounts/clean", MountCleanRequestJSON{Leftovers: approved}, http.StatusOK, &out)
	return out, err
}
