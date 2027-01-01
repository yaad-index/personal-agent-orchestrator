package client

import (
	"context"
	"net/http"
	"net/url"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// Defaults lists every channel's default agent.
func (c *Client) Defaults(ctx context.Context) (apitypes.DefaultsJSON, error) {
	var out apitypes.DefaultsJSON
	err := c.do(ctx, http.MethodGet, "/v1/channels/defaults", nil, http.StatusOK, &out)
	return out, err
}

// SetDefault makes agent the channel's default agent.
func (c *Client) SetDefault(ctx context.Context, channel, agent string) (apitypes.DefaultChangeJSON, error) {
	var out apitypes.DefaultChangeJSON
	err := c.do(ctx, http.MethodPut, "/v1/channels/"+url.PathEscape(channel)+"/default", apitypes.DefaultJSON{Agent: agent}, http.StatusOK, &out)
	return out, err
}

// ClearDefault removes the channel's default agent.
func (c *Client) ClearDefault(ctx context.Context, channel string) (apitypes.DefaultChangeJSON, error) {
	var out apitypes.DefaultChangeJSON
	err := c.do(ctx, http.MethodDelete, "/v1/channels/"+url.PathEscape(channel)+"/default", nil, http.StatusOK, &out)
	return out, err
}
