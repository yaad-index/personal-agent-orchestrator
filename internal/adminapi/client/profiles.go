package client

import (
	"context"
	"net/http"
	"net/url"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// Templates lists the node's templates.
func (c *Client) Templates(ctx context.Context) ([]apitypes.TemplateJSON, error) {
	var out []apitypes.TemplateJSON
	err := c.do(ctx, http.MethodGet, "/v1/templates", nil, http.StatusOK, &out)
	return out, err
}

// Template reads one template with its text.
func (c *Client) Template(ctx context.Context, name string) (apitypes.TemplateFileJSON, error) {
	var out apitypes.TemplateFileJSON
	err := c.do(ctx, http.MethodGet, "/v1/templates/"+url.PathEscape(name), nil, http.StatusOK, &out)
	return out, err
}
