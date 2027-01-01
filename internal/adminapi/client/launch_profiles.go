package client

import (
	"context"
	"net/http"
	"net/url"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// Profile reads one profile.
func (c *Client) LaunchProfile(ctx context.Context, name string) (apitypes.LaunchProfileDetailJSON, error) {
	var out apitypes.LaunchProfileDetailJSON
	err := c.do(ctx, http.MethodGet, "/v1/launch-profiles/"+url.PathEscape(name), nil, http.StatusOK, &out)
	return out, err
}
