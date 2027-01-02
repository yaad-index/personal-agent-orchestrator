package daemon

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The node serves the user surface on its own listener (ADR-0162): /me and
// its API there, no admin route, and the admin's routes to end people's
// sign-ins on the admin listener. The node's owner is reached only on the
// local channel, whose every follower would see what it is sent, so no code
// is sent there.
func TestTheNodeServesTheUserSurfaceOnItsOwnListener(t *testing.T) {
	uln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	n := startNodeWith(t, map[string]string{}, nil, func(o *Options) { o.UserListener = uln })
	me := "http://" + uln.Addr().String()

	call := func(method, url, body string, header map[string]string) (*http.Response, string) {
		req, err := http.NewRequest(method, url, strings.NewReader(body))
		require.NoError(t, err)
		for k, v := range header {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()
		b, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		return resp, string(b)
	}

	resp, page := call("GET", me+"/me/", "", nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, page, `<div id="app">`)
	assert.NotEmpty(t, resp.Header.Get("Content-Security-Policy"))

	for _, path := range []string{"/v1/node", "/v1/temp", "/ui/", "/mcp", "/docs/"} {
		resp, _ := call("GET", me+path, "", map[string]string{"Authorization": "Bearer " + n.token})
		assert.Equal(t, http.StatusNotFound, resp.StatusCode, path)
	}

	resp, _ = call("POST", me+"/me/api/code", `{"name":"alice"}`, map[string]string{"X-Pao-UI": "1"})
	require.Equal(t, http.StatusAccepted, resp.StatusCode)
	deadline := time.After(500 * time.Millisecond)
	for done := false; !done; {
		select {
		case m := <-n.events:
			assert.NotContains(t, m.Text, "sign-in code", "a code never goes to the local channel")
		case <-deadline:
			done = true
		}
	}

	resp, body := call("GET", n.url+"/v1/identity/sessions", "", map[string]string{"Authorization": "Bearer " + n.token})
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var sessions []json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(body), &sessions))
	assert.Empty(t, sessions)
}
