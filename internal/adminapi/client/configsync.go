package client

import (
	"context"
	"net/http"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// ConfigSyncState reads whether the node's configuration folder is git-sourced.
func (c *Client) ConfigSyncState(ctx context.Context) (apitypes.ConfigSyncStateJSON, error) {
	var out apitypes.ConfigSyncStateJSON
	err := c.do(ctx, http.MethodGet, "/v1/config/sync", nil, http.StatusOK, &out)
	return out, err
}

// ConfigSync asks the node to sync its configuration folder.
func (c *Client) ConfigSync(ctx context.Context) (apitypes.ConfigSyncJSON, error) {
	var out apitypes.ConfigSyncJSON
	err := c.do(ctx, http.MethodPost, "/v1/config/sync", nil, http.StatusOK, &out)
	return out, err
}
