package local

import (
	"context"
	"errors"
	"net/http"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// NoticesAPI lists the operator's notices and dismisses one.
type NoticesAPI interface {
	Notices(ctx context.Context) ([]apitypes.NoticeJSON, error)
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
			out = []apitypes.NoticeJSON{}
		}
		writeJSON(w, http.StatusOK, out)
	}))
	mux.HandleFunc("POST /v1/notices/dismiss", s.auth(func(w http.ResponseWriter, r *http.Request) {
		var req apitypes.DismissJSON
		if !decode(w, r, &req) {
			return
		}
		if req.Key == "" || req.Rev == 0 {
			writeError(w, http.StatusBadRequest, "the body must name the notice to dismiss and the revision of it that was shown")
			return
		}
		if err := s.notices.DismissNotice(r.Context(), req.Key, req.Rev); err != nil {
			status := tempStatus(err)
			if errors.Is(err, apitypes.ErrNoticeChanged) {
				status = http.StatusConflict
			}
			writeError(w, status, err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
}

// Notices lists the notices the operator has not dismissed, oldest first.
func (c *Client) Notices(ctx context.Context) ([]apitypes.NoticeJSON, error) {
	var out []apitypes.NoticeJSON
	err := c.do(ctx, http.MethodGet, "/v1/notices", nil, http.StatusOK, &out)
	return out, err
}

// DismissNotice dismisses the notice key as it read at revision rev.
func (c *Client) DismissNotice(ctx context.Context, key string, rev uint64) error {
	return c.do(ctx, http.MethodPost, "/v1/notices/dismiss", apitypes.DismissJSON{Key: key, Rev: rev}, http.StatusNoContent, nil)
}
