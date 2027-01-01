package client

import (
	"context"
	"net/http"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// Budget returns every account's budget.
func (c *Client) Budget(ctx context.Context) ([]apitypes.BudgetJSON, error) {
	var out []apitypes.BudgetJSON
	err := c.do(ctx, http.MethodGet, "/v1/budget", nil, http.StatusOK, &out)
	return out, err
}
