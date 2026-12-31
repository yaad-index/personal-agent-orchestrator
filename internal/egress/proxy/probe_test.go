package proxy_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/egresstest"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/proxy"
)

func TestAProbeSendsTheValueAndSaysOnlyWhatTheHostAnswered(t *testing.T) {
	var seen string
	addr, roots := egresstest.StartTLS(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Get("Authorization")
		switch r.Header.Get("Authorization") {
		case "Bearer good":
			w.WriteHeader(http.StatusOK)
		case "Bearer basic-only":
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			w.WriteHeader(http.StatusUnauthorized)
		default:
			w.Header().Set("WWW-Authenticate", `Bearer realm="api"`)
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	values := map[string]string{"good": "good\n", "bad": "bad", "basic": "basic-only", "empty": " \n"}
	d := &proxy.Driver{
		Secrets: core.SecretResolverFunc(func(name string) ([]byte, error) {
			v, ok := values[name]
			if !ok {
				return nil, errors.New("no secret named " + name)
			}
			return []byte(v), nil
		}),
		LookupNetIP:   egresstest.LookupPublic,
		UpstreamRoots: roots,
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		},
	}
	ctx := context.Background()

	status, form, err := d.Probe(ctx, "good", "a.test")
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, status)
	assert.False(t, form)
	assert.Equal(t, "Bearer good", seen, "the value goes as the proxy puts it in a header: trimmed")

	status, form, err = d.Probe(ctx, "bad", "a.test")
	require.NoError(t, err)
	assert.Equal(t, http.StatusUnauthorized, status)
	assert.False(t, form, "a challenge offering Bearer judged the value")

	status, form, err = d.Probe(ctx, "basic", "a.test")
	require.NoError(t, err)
	assert.Equal(t, http.StatusUnauthorized, status)
	assert.True(t, form, "a challenge without Bearer refused only the form")

	for name, host := range map[string]string{"empty": "a.test", "missing": "a.test", "good": "Not A Host"} {
		_, _, err = d.Probe(ctx, name, host)
		require.Error(t, err, name)
		assert.NotContains(t, err.Error(), "good\n")
	}
}
