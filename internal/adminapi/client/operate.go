package client

import (
	"context"
	"net/http"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// Tags lists the tags the node knows.
func (c *Client) Tags(ctx context.Context) ([]apitypes.TagJSON, error) {
	var out []apitypes.TagJSON
	err := c.do(ctx, http.MethodGet, "/v1/tags", nil, http.StatusOK, &out)
	return out, err
}

// Questions lists the approval questions waiting on the node.
func (c *Client) Questions(ctx context.Context) ([]apitypes.QuestionJSON, error) {
	var out []apitypes.QuestionJSON
	err := c.do(ctx, http.MethodGet, "/v1/questions", nil, http.StatusOK, &out)
	return out, err
}

// LaunchProfiles lists the launchProfiles an agent can be spawned from.
func (c *Client) LaunchProfiles(ctx context.Context) ([]apitypes.LaunchProfileJSON, error) {
	var out []apitypes.LaunchProfileJSON
	err := c.do(ctx, http.MethodGet, "/v1/launch-profiles", nil, http.StatusOK, &out)
	return out, err
}

// LaunchProfileFailures lists the profile files the node left out of its launchProfiles.
func (c *Client) LaunchProfileFailures(ctx context.Context) ([]apitypes.LaunchProfileFailureJSON, error) {
	var out []apitypes.LaunchProfileFailureJSON
	err := c.do(ctx, http.MethodGet, "/v1/launch-profile-failures", nil, http.StatusOK, &out)
	return out, err
}

// Channels lists the node's channels.
func (c *Client) Channels(ctx context.Context) ([]apitypes.ChannelJSON, error) {
	var out []apitypes.ChannelJSON
	err := c.do(ctx, http.MethodGet, "/v1/channels", nil, http.StatusOK, &out)
	return out, err
}

// Bundles lists the tags as bundles.
func (c *Client) Bundles(ctx context.Context) ([]apitypes.BundleJSON, error) {
	var out []apitypes.BundleJSON
	err := c.do(ctx, http.MethodGet, "/v1/bundles", nil, http.StatusOK, &out)
	return out, err
}
