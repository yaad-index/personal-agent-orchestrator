package update

import (
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	acceptsConfig = "#!/bin/sh\n[ \"$1 $2\" = \"config check\" ] && [ -f \"$3\" ] && echo old ok\n"
	refusesConfig = "#!/bin/sh\necho 'config: unknown setting' >&2\nexit 1\n"
)

// release serves a release whose binary for this platform is data.
func release(t *testing.T, data string) *http.Client {
	t.Helper()
	asset, err := assetName(tag, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Skip("platform has no release binary")
	}
	client := releaseClient()
	client.Transport = transport(func(req *http.Request) (*http.Response, error) {
		body := data
		if strings.HasSuffix(req.URL.Path, "/SHA256SUMS") {
			body = fmt.Sprintf("%x  %s\n", sha256.Sum256([]byte(data)), asset)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	return client
}

func TestABuildThatFailsItsStartCheckIsRolledBack(t *testing.T) {
	dir := t.TempDir()
	binary, conf := filepath.Join(dir, "pao"), filepath.Join(dir, "pao.yaml")
	require.NoError(t, os.WriteFile(binary, []byte(acceptsConfig), 0o755))
	require.NoError(t, os.WriteFile(conf, []byte("node: n1\n"), 0o600))
	check := StartCheck{Config: conf, Env: os.Environ()}

	err := install(t.Context(), release(t, refusesConfig), tag, binary, check)
	require.Error(t, err)
	assert.ErrorContains(t, err, "rolled back update")
	assert.ErrorContains(t, err, "config: unknown setting", "what the new build said is in the outcome")
	assert.Equal(t, acceptsConfig, read(t, binary), "the previous build is back")
	assert.NoDirExists(t, binary+".update")

	require.NoError(t, install(t.Context(), release(t, acceptsConfig+"# new\n"), tag, binary, check))
	assert.Equal(t, acceptsConfig+"# new\n", read(t, binary))
}

func TestStartCheckNeedsAConfiguration(t *testing.T) {
	assert.Error(t, StartCheck{}.Restart(t.Context(), "/bin/true"))
	undo, err := StartCheck{}.Migrate(t.Context(), "/bin/true")
	assert.NoError(t, err)
	assert.Nil(t, undo)
}
