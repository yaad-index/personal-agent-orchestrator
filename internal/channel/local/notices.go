package local

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// NoticeJSON is a condition the operator must know of, shown as a banner
// until the operator dismisses it: what failed and why, and since when.
type NoticeJSON struct {
	Key   string    `json:"key"`
	Text  string    `json:"text"`
	Since time.Time `json:"since"`
	// Rev is the notice's revision, which a dismissal names.
	Rev uint64 `json:"rev"`
}

// DismissJSON names the notice to dismiss, as it read when it was shown.
type DismissJSON struct {
	Key string `json:"key"`
	Rev uint64 `json:"rev"`
}

// ErrNoticeChanged is a dismissal of a notice that has changed since it was
// shown, so what it says now was not seen; it is answered 409.
var ErrNoticeChanged = errors.New("the notice has changed since it was shown")

// NoticesAPI lists the operator's notices and dismisses one.
type NoticesAPI interface {
	Notices(ctx context.Context) ([]NoticeJSON, error)
	// DismissNotice hides the notice key, as it read at revision rev, until
	// its condition changes. It returns an error wrapping ErrNotFound for a
	// key no notice has, and one wrapping ErrNoticeChanged when the notice
	// has changed since rev.
	DismissNotice(ctx context.Context, key string, rev uint64) error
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
		if req.Key == "" || req.Rev == 0 {
			writeError(w, http.StatusBadRequest, "the body must name the notice to dismiss and the revision of it that was shown")
			return
		}
		if err := s.notices.DismissNotice(r.Context(), req.Key, req.Rev); err != nil {
			status := tempStatus(err)
			if errors.Is(err, ErrNoticeChanged) {
				status = http.StatusConflict
			}
			writeError(w, status, err.Error())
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

// DismissNotice dismisses the notice key as it read at revision rev.
func (c *Client) DismissNotice(ctx context.Context, key string, rev uint64) error {
	return c.do(ctx, http.MethodPost, "/v1/notices/dismiss", DismissJSON{Key: key, Rev: rev}, http.StatusNoContent, nil)
}
