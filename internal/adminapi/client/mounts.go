package client

import (
	"context"
	"net/http"
	"net/url"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// Mounts lists the mounts; agent, when set, keeps to that agent's.
func (c *Client) Mounts(ctx context.Context, agent string) (apitypes.MountsJSON, error) {
	var out apitypes.MountsJSON
	path := "/v1/mounts"
	if agent != "" {
		path += "?agent=" + url.QueryEscape(agent)
	}
	err := c.do(ctx, http.MethodGet, path, nil, http.StatusOK, &out)
	return out, err
}

// CleanMounts removes the leftovers mounts left behind, those of approved,
// the list the operator was shown, that still are leftovers.
func (c *Client) CleanMounts(ctx context.Context, approved []apitypes.LeftoverJSON) (apitypes.MountCleanJSON, error) {
	var out apitypes.MountCleanJSON
	err := c.do(ctx, http.MethodPost, "/v1/mounts/clean", apitypes.MountCleanRequestJSON{Leftovers: approved}, http.StatusOK, &out)
	return out, err
}
