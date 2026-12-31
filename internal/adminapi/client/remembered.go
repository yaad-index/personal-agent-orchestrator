package client

import (
	"context"
	"net/http"
	"net/url"

	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// Fences lists every deny and ask rule.
func (c *Client) Fences(ctx context.Context) (apitypes.FenceListJSON, error) {
	var out apitypes.FenceListJSON
	err := c.do(ctx, http.MethodGet, "/v1/policy/rules", nil, http.StatusOK, &out)
	return out, err
}

// Remembered lists the remembered approvals.
func (c *Client) Remembered(ctx context.Context) (apitypes.RememberedListJSON, error) {
	var out apitypes.RememberedListJSON
	err := c.do(ctx, http.MethodGet, "/v1/policy/remembered", nil, http.StatusOK, &out)
	return out, err
}

// Remember adds a remembered approval, as an "always" answer would.
func (c *Client) Remember(ctx context.Context, in apitypes.RememberJSON) error {
	return c.do(ctx, http.MethodPost, "/v1/policy/remembered", in, http.StatusOK, nil)
}

// Forget takes a remembered approval back: of tool, the one with match, or with
// cmd the one for that command with scope.
func (c *Client) Forget(ctx context.Context, tool, match string, cmd *action.Command, scope string) (apitypes.ForgetJSON, error) {
	q := url.Values{"tool": {tool}}
	if cmd != nil {
		q.Set("command", cmd.Canonical())
		if scope != "" {
			q.Set("scope", scope)
		}
	} else {
		q.Set("match", match)
	}
	var out apitypes.ForgetJSON
	err := c.do(ctx, http.MethodDelete, "/v1/policy/remembered?"+q.Encode(), nil, http.StatusOK, &out)
	return out, err
}
