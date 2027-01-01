package client

import (
	"context"
	"net/http"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// Reload asks the node to read its configuration again.
func (c *Client) Reload(ctx context.Context) (apitypes.ReloadJSON, error) {
	var out apitypes.ReloadJSON
	err := c.do(ctx, http.MethodPost, "/v1/reload", nil, http.StatusOK, &out)
	return out, err
}
