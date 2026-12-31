package client

import (
	"context"
	"net/http"
	"net/url"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// ChangeAgentTags changes the tags an agent carries and returns them, with
// the changes to its mounts that wait for its next restart.
func (c *Client) ChangeAgentTags(ctx context.Context, name string, change apitypes.TagChangeJSON) (apitypes.AgentTagsJSON, error) {
	var out apitypes.AgentTagsJSON
	err := c.do(ctx, http.MethodPatch, "/v1/agents/"+url.PathEscape(name)+"/tags", change, http.StatusOK, &out)
	return out, err
}
