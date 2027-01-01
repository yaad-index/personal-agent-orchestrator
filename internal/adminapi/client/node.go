package client

import (
	"context"
	"net/http"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// Node reads what the node is and the agents it holds.
func (c *Client) Node(ctx context.Context) (apitypes.NodeJSON, error) {
	var out apitypes.NodeJSON
	err := c.do(ctx, http.MethodGet, "/v1/node", nil, http.StatusOK, &out)
	return out, err
}

// RestartNode asks the node to restart.
func (c *Client) RestartNode(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/v1/node/restart", nil, http.StatusAccepted, nil)
}
