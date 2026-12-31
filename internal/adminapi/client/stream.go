package client

import (
	"context"
	"net/http"
	"net/url"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// SetStream binds an agent's output to a channel (empty clears it) at a level.
func (c *Client) SetStream(ctx context.Context, agent, channel string, level int) error {
	return c.do(ctx, http.MethodPut, "/v1/stream/"+url.PathEscape(agent), apitypes.StreamJSON{Channel: channel, Level: level}, http.StatusNoContent, nil)
}

// View pauses, resumes or backtracks the operator's view of an agent's output.
func (c *Client) View(ctx context.Context, agent, action string, level, entries int) error {
	return c.do(ctx, http.MethodPost, "/v1/view/"+url.PathEscape(agent), apitypes.ViewJSON{Action: action, Level: level, Entries: entries}, http.StatusNoContent, nil)
}
