package local

import (
	"context"
	"net/http"
	"time"
)

// NoticeJSON is a condition the operator must know of, shown as a banner
// until the operator dismisses it: what failed and why, and since when.
type NoticeJSON struct {
	Key   string    `json:"key"`
	Text  string    `json:"text"`
	Since time.Time `json:"since"`
}

// DismissJSON names the notice to dismiss.
type DismissJSON struct {
	Key string `json:"key"`
}

// NoticesAPI lists the operator's notices and dismisses one.
type NoticesAPI interface {
	Notices(ctx context.Context) ([]NoticeJSON, error)
	// DismissNotice hides the notice key until its condition changes. It
	// returns an error wrapping ErrNotFound for a key no notice has.
	DismissNotice(ctx context.Context, key string) error
}

// WithNotices serves the notices at GET /v1/notices and dismisses one at
// POST /v1/notices/dismiss.
func WithNotices(a NoticesAPI) Option { return func(s *Server) { s.notices = a } }

func (s *Server) registerNotices(mux *http.ServeMux) {
	if s.notices == nil {
		return
	}
	mux.HandleFunc("GET /v1/notices", s.auth(func(w http.ResponseWriter, r *http.Request) {
		out, err := s.notices.Notices(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if out == nil {
			out = []NoticeJSON{}
		}
		writeJSON(w, http.StatusOK, out)
	}))
	mux.HandleFunc("POST /v1/notices/dismiss", s.auth(func(w http.ResponseWriter, r *http.Request) {
		var req DismissJSON
		if !decode(w, r, &req) {
			return
		}
		if req.Key == "" {
			writeError(w, http.StatusBadRequest, "the body must name the notice to dismiss")
			return
		}
		if err := s.notices.DismissNotice(r.Context(), req.Key); err != nil {
			writeError(w, tempStatus(err), err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
}

// Notices lists the notices the operator has not dismissed, oldest first.
func (c *Client) Notices(ctx context.Context) ([]NoticeJSON, error) {
	var out []NoticeJSON
	err := c.do(ctx, http.MethodGet, "/v1/notices", nil, http.StatusOK, &out)
	return out, err
}

// DismissNotice dismisses the notice key.
func (c *Client) DismissNotice(ctx context.Context, key string) error {
	return c.do(ctx, http.MethodPost, "/v1/notices/dismiss", DismissJSON{Key: key}, http.StatusNoContent, nil)
}
