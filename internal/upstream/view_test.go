package upstream

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

// viewServer answers a request for a view link as a per-agent browser server
// does, and records each one.
type viewServer struct {
	url    string
	status int
	body   string

	mu   sync.Mutex
	seen []viewRequest
}

type viewRequest struct {
	Method, Path, Agent, Auth, Body string
}

func newViewServer(t *testing.T) *viewServer {
	t.Helper()
	v := &viewServer{status: http.StatusOK, body: `{"url":"http://view.example:6080/v/00ff/","expires":1900000000}`}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		v.mu.Lock()
		v.seen = append(v.seen, viewRequest{r.Method, r.URL.Path, r.Header.Get(AgentHeader), r.Header.Get("Authorization"), string(b)})
		status, body := v.status, v.body
		v.mu.Unlock()
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(ts.Close)
	v.url = ts.URL + "/mcp"
	return v
}

func viewConf(url string) config.MCPUpstream {
	c := perAgentConf(url)
	c.View = true
	return c
}

func viewTok() (string, error) { return "tok", nil }

func TestAViewLinkIsAskedOfTheServerBesideItsURLForTheAgentWithTheCredential(t *testing.T) {
	v := newViewServer(t)
	l, err := New(viewConf(v.url), viewTok).ViewLink(context.Background(), "handle-a")
	require.NoError(t, err)
	assert.Equal(t, ViewLink{URL: "http://view.example:6080/v/00ff/", Expires: time.Unix(1900000000, 0)}, l)
	assert.Equal(t, []viewRequest{{Method: "POST", Path: "/view", Agent: "handle-a", Auth: "Bearer tok"}}, v.seen,
		"the server's own default length: pao names none")
}

func TestAViewLinkIsRefusedWhereThereIsNoneToGive(t *testing.T) {
	v := newViewServer(t)
	_, err := New(perAgentConf(v.url), viewTok).ViewLink(context.Background(), "handle-a")
	assert.ErrorIs(t, err, ErrNoView, "a server not marked view is not asked")
	_, err = New(viewConf(v.url), viewTok).ViewLink(context.Background(), "")
	assert.ErrorIs(t, err, ErrNoView, "for no agent there is nothing to show")
	assert.Empty(t, v.seen)

	v.status, v.body = http.StatusNotFound, "no browser is kept for handle-a\n"
	_, err = New(viewConf(v.url), viewTok).ViewLink(context.Background(), "handle-a")
	assert.ErrorIs(t, err, ErrNoView)
}

func TestAViewLinkTheServerDoesNotGiveIsAnErrorThatNamesNoLink(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		body   string
	}{
		"refused":        {http.StatusUnauthorized, "unauthorized\n"},
		"failed":         {http.StatusInternalServerError, "boom"},
		"not json":       {http.StatusOK, "http://view.example/v/00ff/"},
		"no url":         {http.StatusOK, `{"expires":1900000000}`},
		"not http":       {http.StatusOK, `{"url":"javascript:alert(1)","expires":1900000000}`},
		"no host":        {http.StatusOK, `{"url":"http:///v/00ff/","expires":1900000000}`},
		"another scheme": {http.StatusOK, `{"url":"ftp://view.example/v/00ff/","expires":1900000000}`},
		"no expiry":      {http.StatusOK, `{"url":"http://view.example/v/00ff/"}`},
		"a json array":   {http.StatusOK, `[]`},
	} {
		t.Run(name, func(t *testing.T) {
			v := newViewServer(t)
			v.status, v.body = c.status, c.body
			_, err := New(viewConf(v.url), viewTok).ViewLink(context.Background(), "handle-a")
			require.Error(t, err)
			assert.NotErrorIs(t, err, ErrNoView)
			assert.NotContains(t, err.Error(), "00ff")
		})
	}
}

func TestACatalogAsksTheServerMarkedView(t *testing.T) {
	plain, view := newViewServer(t), newViewServer(t)
	c := NewCatalog(New(perAgentConf(plain.url), viewTok), New(viewConf(view.url), viewTok))
	l, err := c.ViewLink(context.Background(), "handle-a")
	require.NoError(t, err)
	assert.Equal(t, "http://view.example:6080/v/00ff/", l.URL)
	assert.Empty(t, plain.seen)
	assert.Len(t, view.seen, 1)

	_, err = NewCatalog(New(perAgentConf(plain.url), viewTok)).ViewLink(context.Background(), "handle-a")
	assert.ErrorIs(t, err, ErrNoView, "no server marked view gives none")
}
