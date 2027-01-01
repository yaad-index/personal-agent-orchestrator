package client

import (
	"context"
	"net/http"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// Backends lists the backends in use on the node.
func (c *Client) Backends(ctx context.Context) ([]apitypes.BackendJSON, error) {
	var out []apitypes.BackendJSON
	err := c.do(ctx, http.MethodGet, "/v1/backends", nil, http.StatusOK, &out)
	return out, err
}
