package update

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLatestNamesTheTagTheReleasePageRedirectsTo(t *testing.T) {
	for _, tc := range []struct {
		status   int
		location string
		want     string
	}{
		{302, "https://github.com/yaad-index/personal-agent-orchestrator/releases/tag/pao-v1.2.3", "pao-v1.2.3"},
		{302, "https://github.com/yaad-index/personal-agent-orchestrator/releases/tag/v1.2.3", ""},
		{302, "https://github.com/yaad-index/personal-agent-orchestrator/releases", ""},
		{200, "", ""},
		{404, "", ""},
	} {
		client := releaseClient()
		client.Transport = transport(func(req *http.Request) (*http.Response, error) {
			require.Equal(t, latestRelease, req.URL.String())
			h := http.Header{}
			if tc.location != "" {
				h.Set("Location", tc.location)
			}
			return &http.Response{StatusCode: tc.status, Header: h, Body: io.NopCloser(strings.NewReader(""))}, nil
		})
		got, err := latest(t.Context(), client)
		if tc.want == "" {
			assert.Error(t, err, "%d %s", tc.status, tc.location)
			continue
		}
		require.NoError(t, err)
		assert.Equal(t, tc.want, got)
	}
}

func TestCheckRefusesWhatIsNotAPaoRelease(t *testing.T) {
	for _, bad := range []string{"", "latest", "v1.2.3", "pao-v1.2", "pao-v0.34.0", "pao-v0.9.99"} {
		assert.Error(t, Check(bad), bad)
	}
	if Check(FirstSupervised) != nil {
		t.Skip("platform has no release binary")
	}
	for _, good := range []string{FirstSupervised, "pao-v0.35.1", "pao-v0.100.0", "pao-v1.0.0"} {
		assert.NoError(t, Check(good), good)
	}
}
