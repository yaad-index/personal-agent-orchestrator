package client

import (
	"context"
	"net/http"
	"net/url"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// AgentAction runs "start", "stop" or "restart" on an agent.
func (c *Client) AgentAction(ctx context.Context, name, action string) error {
	return c.do(ctx, http.MethodPost, "/v1/agents/"+url.PathEscape(name)+"/"+url.PathEscape(action), nil, http.StatusNoContent, nil)
}

// AgentSession asks where an agent's terminal is on this node.
func (c *Client) AgentSession(ctx context.Context, name string) (apitypes.AgentSessionJSON, error) {
	var out apitypes.AgentSessionJSON
	err := c.do(ctx, http.MethodGet, "/v1/agents/"+url.PathEscape(name)+"/session", nil, http.StatusOK, &out)
	return out, err
}
