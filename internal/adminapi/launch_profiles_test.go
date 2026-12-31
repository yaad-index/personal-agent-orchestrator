package adminapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/adminapi/client"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

func TestOneLaunchProfileIsReadByTheOperator(t *testing.T) {
	want := apitypes.LaunchProfileDetailJSON{Name: "researcher", Backend: "claude-code", Tools: []string{}, Agents: []string{"r-1"},
		Workdir: apitypes.LaunchProfileWorkdirJSON{Git: &apitypes.LaunchProfileGitJSON{URL: "https://example.org/r.git", Ref: "main"}, Files: []string{}}}
	var asked string
	_, ts := newServer(t, &fakeLayer{}, WithLaunchProfile(func(name string) (apitypes.LaunchProfileDetailJSON, error) {
		asked = name
		if name == "broken" {
			return apitypes.LaunchProfileDetailJSON{}, errors.New("launchProfiles do not load")
		}
		if name != want.Name {
			return apitypes.LaunchProfileDetailJSON{}, fmt.Errorf("profile %q: %w", name, apitypes.ErrNotFound)
		}
		return want, nil
	}))
	c := &client.Client{URL: ts.URL, Token: token}
	got, err := c.LaunchProfile(context.Background(), "researcher")
	require.NoError(t, err)
	assert.Equal(t, want, got)

	_, err = c.LaunchProfile(context.Background(), "a/b")
	require.Error(t, err)
	assert.Equal(t, "a/b", asked, "a name is passed as one path element")
	assert.Equal(t, http.StatusNotFound, do(t, ts, "GET", "/v1/launch-profiles/nope", "", bearer()).StatusCode)
	assert.Equal(t, http.StatusInternalServerError, do(t, ts, "GET", "/v1/launch-profiles/broken", "", bearer()).StatusCode, "launchProfiles that do not load are the page's error")
	assert.Equal(t, http.StatusUnauthorized, send(t, "GET", ts.URL+"/v1/launch-profiles/researcher", "", nil, nil))

	_, plain := newServer(t, &fakeLayer{})
	assert.Equal(t, http.StatusNotFound, do(t, plain, "GET", "/v1/launch-profiles/researcher", "", bearer()).StatusCode)
}
