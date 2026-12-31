package client

import (
	"context"
	"net/http"
	"net/url"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// Prompts lists the menu questions waiting on this node.
func (c *Client) Prompts(ctx context.Context) ([]apitypes.PromptQuestionJSON, error) {
	var out []apitypes.PromptQuestionJSON
	err := c.do(ctx, http.MethodGet, "/v1/prompts", nil, http.StatusOK, &out)
	return out, err
}

// Choose answers a menu question.
func (c *Client) Choose(ctx context.Context, id, choice string) error {
	return c.do(ctx, http.MethodPost, "/v1/prompts/"+url.PathEscape(id), map[string]string{"choice": choice}, http.StatusNoContent, nil)
}
