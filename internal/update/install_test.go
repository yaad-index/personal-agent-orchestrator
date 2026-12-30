package update

import (
	"context"
	"crypto/sha256"
	"errors"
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

const tag = "pao-v1.2.3"

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func fixture(t *testing.T, data string) (*http.Client, string) {
	t.Helper()
	asset, err := assetName(tag, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Skip("platform has no release binary")
	}
	binary := filepath.Join(t.TempDir(), "pao")
	require.NoError(t, os.WriteFile(binary, []byte("old"), 0750))
	require.NoError(t, os.Chmod(binary, 0750))
	client := releaseClient()
	client.Transport = transport(func(req *http.Request) (*http.Response, error) {
		var body string
		switch req.URL.String() {
		case releases + tag + "/SHA256SUMS":
			body = fmt.Sprintf("%x  other\n%x  %s\n", sha256.Sum256([]byte("other")), sha256.Sum256([]byte("new")), asset)
		case releases + tag + "/" + asset:
			body = data
		default:
			t.Fatalf("unexpected URL %s", req.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	return client, binary
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(data)
}

type supervisor struct {
	t                                         *testing.T
	events                                    []string
	migrateErr, startErr, undoErr, restoreErr error
	cancel                                    context.CancelFunc
}

func (s *supervisor) Migrate(_ context.Context, binary string) (func() error, error) {
	s.events = append(s.events, "migrate "+read(s.t, binary))
	assert.Equal(s.t, "old", read(s.t, filepath.Join(binary+".update", "previous")))
	return func() error {
		s.events = append(s.events, "undo")
		return s.undoErr
	}, s.migrateErr
}

func (s *supervisor) Restart(ctx context.Context, binary string) error {
	build := read(s.t, binary)
	s.events = append(s.events, "restart "+build)
	if build == "old" {
		assert.NoError(s.t, ctx.Err())
		return s.restoreErr
	}
	if s.cancel != nil {
		s.cancel()
	}
	return s.startErr
}

func TestInstall(t *testing.T) {
	client, path := fixture(t, "new")
	node := &supervisor{t: t}
	require.NoError(t, install(t.Context(), client, tag, path, node))
	assert.Equal(t, []string{"migrate new", "restart new"}, node.events)
	assert.Equal(t, "new", read(t, path))
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0750), info.Mode().Perm())
	assert.NoDirExists(t, path+".update")
}

func TestRejectedDownloadDoesNotReplaceBuild(t *testing.T) {
	for _, body := range []string{"", "damaged"} {
		client, path := fixture(t, body)
		node := &supervisor{t: t}
		err := install(t.Context(), client, tag, path, node)
		require.Error(t, err)
		if body != "" {
			assert.ErrorContains(t, err, "checksum mismatch")
		}
		assert.Empty(t, node.events)
		assert.Equal(t, "old", read(t, path))
		assert.NoDirExists(t, path+".update")
	}
}

func TestRollback(t *testing.T) {
	failure := errors.New("update failed")
	recovery := errors.New("recovery failed")
	for _, tc := range []struct {
		name                          string
		migrate, start, undo, restore error
		events                        []string
	}{
		{"migration", failure, nil, nil, nil, []string{"migrate new", "undo", "restart old"}},
		{"startup", nil, failure, nil, nil, []string{"migrate new", "restart new", "undo", "restart old"}},
		{"undo", nil, failure, recovery, nil, []string{"migrate new", "restart new", "undo"}},
		{"old start", nil, failure, nil, recovery, []string{"migrate new", "restart new", "undo", "restart old"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, path := fixture(t, "new")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			node := &supervisor{t: t, migrateErr: tc.migrate, startErr: tc.start, undoErr: tc.undo, restoreErr: tc.restore, cancel: cancel}
			err := install(ctx, client, tag, path, node)
			require.ErrorIs(t, err, failure)
			assert.Equal(t, tc.events, node.events)
			assert.Equal(t, "old", read(t, path))
			if tc.undo != nil || tc.restore != nil {
				assert.ErrorIs(t, err, recovery)
				assert.DirExists(t, path+".update")
				assert.ErrorIs(t, install(t.Context(), client, tag, path, node), os.ErrExist)
			} else {
				assert.NoDirExists(t, path+".update")
			}
		})
	}
}

func TestReleaseContract(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		name, err := assetName(tag, "linux", arch)
		require.NoError(t, err)
		assert.Equal(t, "pao_1.2.3_linux_"+arch, name)
	}
	for _, bad := range []string{"latest", "pao-v1.2.3/other", "pao-v01.2.3", "v1.2.3"} {
		_, err := assetName(bad, "linux", "amd64")
		assert.Error(t, err)
	}
	_, err := assetName(tag, "linux", "386")
	assert.Error(t, err)
	_, err = assetName(tag, "other", "amd64")
	assert.Error(t, err)
	line := strings.Repeat("a", 64) + "  pao\n"
	for _, manifest := range []string{"", line + line, "short  pao", strings.Repeat("z", 64) + "  pao", strings.TrimSpace(line) + ".other"} {
		_, err := checksum(manifest, "pao")
		assert.Error(t, err)
	}
}

func TestDownloadLimits(t *testing.T) {
	for _, tc := range []struct {
		status int
		size   int
		ok     bool
	}{{200, 4, true}, {200, 5, false}, {200, 0, false}, {404, 4, false}, {206, 4, false}} {
		client := releaseClient()
		client.Transport = transport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(strings.Repeat("x", tc.size)))}, nil
		})
		err := fetch(t.Context(), client, releases+tag+"/SHA256SUMS", io.Discard, 4)
		assert.Equal(t, tc.ok, err == nil, "status %d size %d", tc.status, tc.size)
	}
}

func TestInstallRequiresSupervisorAndRegularFile(t *testing.T) {
	_, path := fixture(t, "new")
	require.Error(t, Install(t.Context(), tag, path, nil))
	link := path + ".link"
	require.NoError(t, os.Symlink(path, link))
	require.ErrorContains(t, Install(t.Context(), tag, link, &supervisor{t: t}), "regular executable")
	assert.Equal(t, "old", read(t, path))
}

func TestDownloadFailureOmitsSignedRedirect(t *testing.T) {
	client := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/asset" {
			return &http.Response{StatusCode: 302, Header: http.Header{"Location": {"/file?signature=private-value"}}, Body: http.NoBody}, nil
		}
		return nil, errors.New("connection refused")
	})}
	err := fetch(t.Context(), client, "https://example.invalid/asset", io.Discard, 100)
	require.ErrorContains(t, err, "connection refused")
	assert.NotContains(t, err.Error(), "private-value")
}
