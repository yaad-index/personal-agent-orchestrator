package adminapi

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/adminapi/client"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

type fakeTagger struct {
	name   string
	change apitypes.TagChangeJSON
	err    error
}

func (f *fakeTagger) ChangeAgentTags(_ context.Context, name string, c apitypes.TagChangeJSON) (apitypes.AgentTagsJSON, error) {
	f.name, f.change = name, c
	return apitypes.AgentTagsJSON{Tags: []string{"team", "night"}, Mounts: []string{"Tag night adds /srv/n at n. b is running, so the folder appears after its next restart."}}, f.err
}

func TestAnAgentsTagsChangeOnlyWithTheOperatorsToken(t *testing.T) {
	f := &fakeTagger{}
	_, ts := newServer(t, &fakeLayer{}, WithAgentTags(f))
	for _, auth := range []string{"", "Bearer wrong"} {
		resp := do(t, ts, http.MethodPatch, "/v1/agents/b/tags", `{"add":["x"]}`, auth)
		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, auth)
	}
	assert.Empty(t, f.name, "nothing reached the tagger")

	c := &client.Client{URL: ts.URL, Token: token}
	out, err := c.ChangeAgentTags(context.Background(), "b", apitypes.TagChangeJSON{Add: []string{"night"}, Remove: []string{"old"}})
	require.NoError(t, err)
	assert.Equal(t, []string{"team", "night"}, out.Tags)
	assert.Equal(t, []string{"Tag night adds /srv/n at n. b is running, so the folder appears after its next restart."}, out.Mounts, "a mount change waiting is said")
	assert.Equal(t, "b", f.name)
	assert.Equal(t, apitypes.TagChangeJSON{Add: []string{"night"}, Remove: []string{"old"}}, f.change)

	f.err = errors.Join(apitypes.ErrNotFound, errors.New("no agent \"b\""))
	_, err = c.ChangeAgentTags(context.Background(), "b", apitypes.TagChangeJSON{Add: []string{"x"}})
	assert.ErrorContains(t, err, "404")
}
