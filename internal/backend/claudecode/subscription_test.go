package claudecode

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

const secret = "sk-ant-oat-SECRET-TOKEN"

func credsFile(t *testing.T, token string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "credentials.json")
	require.NoError(t, os.WriteFile(p, []byte(`{"claudeAiOauth":{"accessToken":"`+token+`","refreshToken":"r","expiresAt":1}}`), 0o600))
	return p
}

func usageServer(t *testing.T, status int, body string) (*httptest.Server, *http.Header) {
	t.Helper()
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, &got
}

const usage = `{"five_hour":{"utilization":46.0,"resets_at":"2026-11-21T18:19:59.634255+00:00"},"seven_day":{"utilization":7.0,"resets_at":"2026-11-28T12:59:59.634279+00:00"},"extra_usage":{"is_enabled":false}}`

func TestTheSubscriptionReaderReadsTheShareLeftOfEachWindow(t *testing.T) {
	srv, hdr := usageServer(t, 200, usage)
	f, err := Subscription{Credentials: credsFile(t, secret), URL: srv.URL}.Read(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "Bearer "+secret, hdr.Get("Authorization"))
	assert.Equal(t, "oauth-2025-04-20", hdr.Get("anthropic-beta"))
	assert.InDelta(t, 93.0, f.Week.Left, 1e-9, "left is 100 minus the share used")
	assert.InDelta(t, 54.0, f.FiveHour.Left, 1e-9)
	assert.Equal(t, time.Date(2026, 11, 28, 12, 59, 59, 634279000, time.UTC), f.Week.Resets.UTC())
}

func TestTheSubscriptionReaderReadsTheTokenAfreshEachTime(t *testing.T) {
	srv, hdr := usageServer(t, 200, usage)
	path := credsFile(t, "first")
	r := Subscription{Credentials: path, URL: srv.URL}
	_, err := r.Read(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "Bearer first", hdr.Get("Authorization"))
	// Claude Code refreshed its token and rewrote the file.
	require.NoError(t, os.WriteFile(path, []byte(`{"claudeAiOauth":{"accessToken":"second"}}`), 0o600))
	_, err = r.Read(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "Bearer second", hdr.Get("Authorization"))
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.JSONEq(t, `{"claudeAiOauth":{"accessToken":"second"}}`, string(b), "the reader never writes the file")
}

func TestTheSubscriptionReaderFailsWithoutGuessingOrLeakingTheToken(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		body   string
		creds  func(t *testing.T) string
		want   string
	}{
		"refused token":    {401, `{"error":"` + secret + `"}`, nil, "refused the login's token (HTTP 401)"},
		"server error":     {500, secret, nil, "HTTP 500"},
		"not json":         {200, "<html>" + secret, nil, "not the expected JSON"},
		"no five-hour":     {200, `{"seven_day":{"utilization":7}}`, nil, "no five_hour utilization"},
		"null week":        {200, `{"five_hour":{"utilization":1},"seven_day":null}`, nil, "no seven_day utilization"},
		"null utilization": {200, `{"five_hour":{"utilization":null},"seven_day":{"utilization":7}}`, nil, "no five_hour utilization"},
		"over 100":         {200, `{"five_hour":{"utilization":101},"seven_day":{"utilization":7}}`, nil, "outside 0-100"},
		"bad reset":        {200, `{"five_hour":{"utilization":1,"resets_at":"soon"},"seven_day":{"utilization":7}}`, nil, "resets_at is not a time"},
		"no creds file":    {200, usage, func(t *testing.T) string { return filepath.Join(t.TempDir(), "missing.json") }, "credentials file"},
		"creds not json": {200, usage, func(t *testing.T) string {
			p := credsFile(t, "")
			require.NoError(t, os.WriteFile(p, []byte(secret), 0o600))
			return p
		}, "credentials file is not the expected JSON"},
		"no token": {200, usage, func(t *testing.T) string { return credsFile(t, "") }, "holds no access token"},
	} {
		srv, _ := usageServer(t, c.status, c.body)
		creds := credsFile(t, secret)
		if c.creds != nil {
			creds = c.creds(t)
		}
		_, err := Subscription{Credentials: creds, URL: srv.URL}.Read(context.Background())
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), c.want, name)
		assert.NotContains(t, err.Error(), secret, name)
		assert.NotContains(t, err.Error(), "SECRET", name)
	}
}

func TestATransportErrorDoesNotCarryTheRequest(t *testing.T) {
	srv, _ := usageServer(t, 200, usage)
	srv.Close()
	_, err := Subscription{Credentials: credsFile(t, secret), URL: srv.URL + "/usage?x=1"}.Read(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "usage request failed")
	assert.NotContains(t, err.Error(), secret)
	assert.NotContains(t, err.Error(), "x=1", "the URL is left out")
}

func TestARateLimitOrServerErrorIsTransientAndARefusalIsNot(t *testing.T) {
	for name, c := range map[string]struct {
		status    int
		header    string
		transient bool
		after     time.Duration
	}{
		"429 with seconds": {429, "120", true, 2 * time.Minute},
		"429 bare":         {429, "", true, 0},
		"503":              {503, "", true, 0},
		"500":              {500, "", true, 0},
		"401":              {401, "", false, 0},
		"403":              {403, "", false, 0},
		"404":              {404, "", false, 0},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if c.header != "" {
				w.Header().Set("Retry-After", c.header)
			}
			w.WriteHeader(c.status)
		}))
		_, err := Subscription{Credentials: credsFile(t, secret), URL: srv.URL}.Read(context.Background())
		srv.Close()
		require.Error(t, err, name)
		var tr *core.TransientReadError
		assert.Equal(t, c.transient, errors.As(err, &tr), name)
		if c.transient {
			assert.Equal(t, c.after, tr.RetryAfter, name)
		}
		assert.NotContains(t, err.Error(), secret, name)
	}
	srv, _ := usageServer(t, 200, usage)
	srv.Close()
	_, err := Subscription{Credentials: credsFile(t, secret), URL: srv.URL}.Read(context.Background())
	var tr *core.TransientReadError
	assert.True(t, errors.As(err, &tr), "no connection passes too")
}

func TestRetryAfterIsReadInSecondsOrAsADate(t *testing.T) {
	now := time.Date(2026, 11, 21, 19, 0, 0, 0, time.UTC)
	assert.Equal(t, 90*time.Second, retryAfter("90", now))
	assert.Equal(t, 5*time.Minute, retryAfter(now.Add(5*time.Minute).Format(http.TimeFormat), now))
	for _, v := range []string{"", "-3", "0", "soon", now.Add(-time.Minute).Format(http.TimeFormat)} {
		assert.Zero(t, retryAfter(v, now), v)
	}
}
