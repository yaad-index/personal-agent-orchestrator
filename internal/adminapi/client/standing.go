package client

import (
	"context"
	"net/http"
	"net/url"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// StandingBindings lists the standing bindings, of one agent when agent is not empty.
func (c *Client) StandingBindings(ctx context.Context, agent string) (apitypes.StandingListJSON, error) {
	path := "/v1/bindings"
	if agent != "" {
		path += "?agent=" + url.QueryEscape(agent)
	}
	var out apitypes.StandingListJSON
	err := c.do(ctx, http.MethodGet, path, nil, http.StatusOK, &out)
	return out, err
}

// BindStanding sets a standing binding.
func (c *Client) BindStanding(ctx context.Context, b apitypes.StandingJSON) (apitypes.StandingJSON, error) {
	var out apitypes.StandingJSON
	err := c.do(ctx, http.MethodPost, "/v1/bindings", b, http.StatusOK, &out)
	return out, err
}

// UnbindStanding removes a standing binding set while the node runs.
func (c *Client) UnbindStanding(ctx context.Context, b apitypes.StandingJSON) (apitypes.StandingJSON, error) {
	q := url.Values{"agent": {b.Agent}, "to": {b.To}}
	if b.Stream != "" {
		q.Set("stream", b.Stream)
	}
	var out apitypes.StandingJSON
	err := c.do(ctx, http.MethodDelete, "/v1/bindings?"+q.Encode(), nil, http.StatusOK, &out)
	return out, err
}
