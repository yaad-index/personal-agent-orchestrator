package client

import (
	"context"
	"net/http"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// Skills reads the node's skills.
func (c *Client) Skills(ctx context.Context) (apitypes.SkillsJSON, error) {
	var out apitypes.SkillsJSON
	err := c.do(ctx, http.MethodGet, "/v1/skills", nil, http.StatusOK, &out)
	return out, err
}
