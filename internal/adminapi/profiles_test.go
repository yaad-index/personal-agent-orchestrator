package adminapi

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/adminapi/client"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// fakeProfiles is a node with one template, researcher.
type fakeProfiles struct{}

func (fakeProfiles) Templates() ([]apitypes.TemplateJSON, error) {
	return []apitypes.TemplateJSON{{Name: "researcher", Backend: "claude-code"}}, nil
}

func (fakeProfiles) Template(name string) (apitypes.TemplateFileJSON, error) {
	if name != "researcher" {
		return apitypes.TemplateFileJSON{}, fmt.Errorf("%w: template %q", apitypes.ErrNotFound, name)
	}
	return apitypes.TemplateFileJSON{TemplateJSON: apitypes.TemplateJSON{Name: name, Backend: "claude-code"}, Text: "backend: claude-code\n"}, nil
}

// Templates are read, never written, and there are no agent files to read or
// write any more: every agent is started from a profile (ADR-0146).
func TestTemplatesAreReadAndAgentFilesAreNoRoute(t *testing.T) {
	_, ts := newServer(t, &fakeLayer{}, WithProfiles(fakeProfiles{}))
	c := &client.Client{URL: ts.URL, Token: token}

	list, err := c.Templates(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []apitypes.TemplateJSON{{Name: "researcher", Backend: "claude-code"}}, list)
	one, err := c.Template(context.Background(), "researcher")
	require.NoError(t, err)
	assert.Equal(t, "backend: claude-code\n", one.Text)
	_, err = c.Template(context.Background(), "nobody")
	require.Error(t, err)

	for _, r := range []struct{ method, path string }{
		{"GET", "/v1/profiles"},
		{"GET", "/v1/profiles/a"},
		{"POST", "/v1/profiles"},
		{"PUT", "/v1/profiles/a"},
		{"PUT", "/v1/agents/a/log"},
	} {
		resp := do(t, ts, r.method, r.path, "{}", bearer())
		_ = resp.Body.Close()
		assert.Contains(t, []int{http.StatusNotFound, http.StatusMethodNotAllowed}, resp.StatusCode, "%s %s", r.method, r.path)
	}
}
