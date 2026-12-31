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

type fakeReload struct {
	out   apitypes.ReloadJSON
	err   error
	calls int
}

func (f *fakeReload) Reload(context.Context) (apitypes.ReloadJSON, error) {
	f.calls++
	return f.out, f.err
}

func TestAReloadIsTheOperatorsAndReportsWhatItDid(t *testing.T) {
	r := &fakeReload{out: apitypes.ReloadJSON{Applied: []string{"Tags"}}}
	_, ts := newServer(t, &fakeLayer{}, WithReload(r))
	assert.Equal(t, http.StatusUnauthorized, do(t, ts, http.MethodPost, "/v1/reload", "", "").StatusCode)
	assert.Equal(t, 0, r.calls, "an unauthenticated reload reads nothing")

	c := &client.Client{URL: ts.URL, Token: token}
	got, err := c.Reload(context.Background())
	require.NoError(t, err)
	assert.Equal(t, apitypes.ReloadJSON{Applied: []string{"Tags"}, Notes: []string{}}, got)

	r.err = errors.New("the configuration was not reloaded: it changes Listen, which only a restart takes of pao")
	_, err = c.Reload(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "it changes Listen", "the reason comes back whole")
}

func TestWithNoReloadThereIsNoRoute(t *testing.T) {
	_, ts := newServer(t, &fakeLayer{})
	assert.Equal(t, http.StatusNotFound, do(t, ts, http.MethodPost, "/v1/reload", "", bearer()).StatusCode)
}
