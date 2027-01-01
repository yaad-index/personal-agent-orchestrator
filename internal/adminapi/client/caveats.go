package client

import (
	"context"
	"net/http"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// Caveats reads what pao does not enforce on the node.
func (c *Client) Caveats(ctx context.Context) (apitypes.CaveatsJSON, error) {
	var out apitypes.CaveatsJSON
	err := c.do(ctx, http.MethodGet, "/v1/caveats", nil, http.StatusOK, &out)
	return out, err
}
