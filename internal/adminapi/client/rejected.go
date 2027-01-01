package client

import (
	"context"
	"net/http"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// Rejected lists the rejected inbounds, the most recent first.
func (c *Client) Rejected(ctx context.Context) ([]apitypes.RejectedJSON, error) {
	var out []apitypes.RejectedJSON
	err := c.do(ctx, http.MethodGet, "/v1/inbound/rejected", nil, http.StatusOK, &out)
	return out, err
}
