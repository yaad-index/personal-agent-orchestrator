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

type fakeConfigSync struct {
	state apitypes.ConfigSyncStateJSON
	out   apitypes.ConfigSyncJSON
	err   error
	calls int
}

func (f *fakeConfigSync) State(context.Context) apitypes.ConfigSyncStateJSON { return f.state }

func (f *fakeConfigSync) Sync(context.Context) (apitypes.ConfigSyncJSON, error) {
	f.calls++
	return f.out, f.err
}

func TestAConfigSyncIsTheOperatorsAndReportsWhatItDid(t *testing.T) {
	f := &fakeConfigSync{state: apitypes.ConfigSyncStateJSON{Git: true, Commit: "abc", Branch: "main"}, out: apitypes.ConfigSyncJSON{Previous: "a", Current: "b", Changed: true, Branch: "main"}}
	_, ts := newServer(t, &fakeLayer{}, WithConfigSync(f))
	assert.Equal(t, http.StatusUnauthorized, do(t, ts, http.MethodPost, "/v1/config/sync", "", "").StatusCode)
	assert.Equal(t, http.StatusUnauthorized, do(t, ts, http.MethodGet, "/v1/config/sync", "", "").StatusCode)
	assert.Equal(t, 0, f.calls, "an unauthenticated sync moves nothing")

	c := &client.Client{URL: ts.URL, Token: token}
	st, err := c.ConfigSyncState(context.Background())
	require.NoError(t, err)
	assert.Equal(t, f.state, st)

	got, err := c.ConfigSync(context.Background())
	require.NoError(t, err)
	assert.Equal(t, apitypes.ConfigSyncJSON{Previous: "a", Current: "b", Changed: true, Branch: "main", Applied: []string{}, Notes: []string{}, RestartOnly: []string{}}, got)

	f.err = errors.New("commit 0123456789ab does not validate: agent \"a\": unknown profile")
	_, err = c.ConfigSync(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "does not validate: agent", "the refusal comes back whole")
}

func TestWithNoConfigSyncThereIsNoRoute(t *testing.T) {
	_, ts := newServer(t, &fakeLayer{})
	assert.Equal(t, http.StatusNotFound, do(t, ts, http.MethodPost, "/v1/config/sync", "", bearer()).StatusCode)
	assert.Equal(t, http.StatusNotFound, do(t, ts, http.MethodGet, "/v1/config/sync", "", bearer()).StatusCode)
}
