package client

import (
	"context"
	"net/http"
	"net/url"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// ChannelConfig lists the configuration's channels.
func (c *Client) ChannelConfig(ctx context.Context) (apitypes.ChannelConfigListJSON, error) {
	var out apitypes.ChannelConfigListJSON
	err := c.do(ctx, http.MethodGet, "/v1/config/channels", nil, http.StatusOK, &out)
	return out, err
}

// PutChannelConfig defines or redefines a channel in the managed file.
func (c *Client) PutChannelConfig(ctx context.Context, ch apitypes.ChannelConfigJSON) error {
	return c.do(ctx, http.MethodPut, "/v1/config/channels/"+url.PathEscape(ch.Name), ch, http.StatusNoContent, nil)
}

// ClaimChannel asks pao for a token the owner of the channel ch would define
// posts in its conversation to define it.
func (c *Client) ClaimChannel(ctx context.Context, ch apitypes.ChannelConfigJSON) (apitypes.ClaimTokenJSON, error) {
	var out apitypes.ClaimTokenJSON
	err := c.do(ctx, http.MethodPost, "/v1/config/channels/"+url.PathEscape(ch.Name)+"/claim", ch, http.StatusOK, &out)
	return out, err
}

// DeleteChannelConfig removes a channel from the managed file.
func (c *Client) DeleteChannelConfig(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodDelete, "/v1/config/channels/"+url.PathEscape(name), nil, http.StatusNoContent, nil)
}
