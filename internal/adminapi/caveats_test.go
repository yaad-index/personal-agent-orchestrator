package adminapi

import (
	"context"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/adminapi/client"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

func TestTheCaveatsAreReadByTheOperator(t *testing.T) {
	want := apitypes.CaveatsJSON{
		Node:   []apitypes.CaveatJSON{{Key: "shared-user", Title: "Agents run as the node's user", Means: "means", Remedy: "remedy"}},
		Agents: []apitypes.AgentCaveatsJSON{{Agent: "bee", Caveats: []apitypes.CaveatJSON{{Key: "unconfined", Title: "Runs unconfined", Means: "means", Remedy: "remedy"}}}},
	}
	calls := 0
	_, ts := newServer(t, &fakeLayer{}, WithCaveats(func() apitypes.CaveatsJSON { calls++; return want }))
	c := &client.Client{URL: ts.URL, Token: token}
	got, err := c.Caveats(context.Background())
	require.NoError(t, err)
	assert.Equal(t, want, got)
	_, err = c.Caveats(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 2, calls, "the caveats are computed afresh at each call")

	assert.Equal(t, http.StatusUnauthorized, send(t, "GET", ts.URL+"/v1/caveats", "", nil, nil))

	_, plain := newServer(t, &fakeLayer{})
	assert.Equal(t, http.StatusNotFound, do(t, plain, "GET", "/v1/caveats", "", bearer()).StatusCode)
}

func TestNoCaveatsAreServedAsEmptyLists(t *testing.T) {
	_, ts := newServer(t, &fakeLayer{}, WithCaveats(func() apitypes.CaveatsJSON { return apitypes.CaveatsJSON{} }))
	res := do(t, ts, "GET", "/v1/caveats", "", bearer())
	require.Equal(t, http.StatusOK, res.StatusCode)
	body, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	assert.JSONEq(t, `{"node":[],"agents":[]}`, string(body), "the page reads lists, never null")
}
