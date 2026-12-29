package local

import (
	"context"
	"net/http"
)

// ReloadJSON is what a reload did (ADR-0120 point 6): the settings it put in
// effect, and the notes the configuration's check makes beside it.
type ReloadJSON struct {
	// Applied are the settings the reload changed; empty when the file changed
	// nothing.
	Applied []string `json:"applied"`
	// Notes are what the configuration's check says beside it.
	Notes []string `json:"notes"`
	// Mounts are the changes to running agents' mounts the reload made that
	// wait for each agent's next restart, a line each (ADR-0143).
	Mounts []string `json:"mounts,omitempty"`
}

// ReloadAPI reads the node's configuration again and puts it in effect, whole
// or not at all (ADR-0120). An error means nothing changed, and says why.
type ReloadAPI interface {
	Reload(ctx context.Context) (ReloadJSON, error)
}

// WithReload serves POST /v1/reload.
func WithReload(a ReloadAPI) Option { return func(s *Server) { s.reload = a } }

func (s *Server) registerReload(mux *http.ServeMux) {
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

// Reload asks the node to read its configuration again.
func (c *Client) Reload(ctx context.Context) (ReloadJSON, error) {
	var out ReloadJSON
	err := c.do(ctx, http.MethodPost, "/v1/reload", nil, http.StatusOK, &out)
	return out, err
}
