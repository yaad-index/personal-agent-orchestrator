package client

import (
	"context"
	"net/http"
	"net/url"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// Grants lists the grants, of one subject when subject is not empty.
func (c *Client) Grants(ctx context.Context, subject string) (apitypes.GrantsJSON, error) {
	path := "/v1/access/grants"
	if subject != "" {
		path += "?subject=" + url.QueryEscape(subject)
	}
	var out apitypes.GrantsJSON
	err := c.do(ctx, http.MethodGet, path, nil, http.StatusOK, &out)
	return out, err
}

// AddGrant adds a grant.
func (c *Client) AddGrant(ctx context.Context, g apitypes.GrantJSON) (apitypes.GrantChangeJSON, error) {
	var out apitypes.GrantChangeJSON
	err := c.do(ctx, http.MethodPost, "/v1/access/grants", g, http.StatusOK, &out)
	return out, err
}

// RemoveGrant revokes a grant.
func (c *Client) RemoveGrant(ctx context.Context, g apitypes.GrantJSON) (apitypes.GrantChangeJSON, error) {
	q := url.Values{"subject": {g.Subject}, "kind": {g.Kind}}
	if g.Name != "" {
		q.Set("name", g.Name)
	}
	if g.Tag != "" {
		q.Set("tag", g.Tag)
	}
	var out apitypes.GrantChangeJSON
	err := c.do(ctx, http.MethodDelete, "/v1/access/grants?"+q.Encode(), nil, http.StatusOK, &out)
	return out, err
}
