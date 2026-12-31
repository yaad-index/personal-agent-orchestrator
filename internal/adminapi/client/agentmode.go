package client

import (
	"context"
	"net/http"
	"net/url"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// AgentMode reads an agent's permission mode.
func (c *Client) AgentMode(ctx context.Context, name string) (apitypes.AgentModeJSON, error) {
	var out apitypes.AgentModeJSON
	err := c.do(ctx, http.MethodGet, "/v1/agents/"+url.PathEscape(name)+"/mode", nil, http.StatusOK, &out)
	return out, err
}

// SetAgentMode sets an agent's permission mode and returns it as it stands.
func (c *Client) SetAgentMode(ctx context.Context, name, mode string) (apitypes.AgentModeJSON, error) {
	var out apitypes.AgentModeJSON
	err := c.do(ctx, http.MethodPut, "/v1/agents/"+url.PathEscape(name)+"/mode", apitypes.ModeChangeJSON{Mode: mode}, http.StatusOK, &out)
	return out, err
}
