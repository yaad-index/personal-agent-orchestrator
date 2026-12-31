package client

import (
	"context"
	"net/http"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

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
