package budget

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/testdir"
)

// serveReports serves b's report handler on a unix socket, as the node's gate
// socket does, and returns the socket's path.
func serveReports(t *testing.T, b *Book, accounts map[string]string) string {
	t.Helper()
	dir, err := testdir.New("pao-report")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "gate.sock")
	ln, err := net.Listen("unix", sock)
	require.NoError(t, err)
	mux := http.NewServeMux()
	mux.Handle("POST "+ReportPath, ReportHandler(b, func(agent string) (string, bool) {
		a, ok := accounts[agent]
		return a, ok
	}))
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: time.Second}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return sock
}

// An agent's report goes to the account it draws on, its figure whole.
func TestAReportReachesTheAgentsAccount(t *testing.T) {
	c := &clock{now: t0}
	b, _ := reportedBook(t, "", c)
	sock := serveReports(t, b, map[string]string{"bee": "sub", "ant": "read", "none": ""})
	f := Figure{Week: Window{Left: 40, Resets: t0.Add(72 * time.Hour)}, FiveHour: Window{Left: 90}}
	require.NoError(t, PostReport(context.Background(), sock, "bee", Report{Figure: &f, Called: true}))
	s := b.Status("sub")
	assert.Equal(t, Readable, s.State)
	assert.True(t, f.Week.Resets.Equal(s.Figure.Week.Resets))
	assert.InDelta(t, 40, s.Figure.Week.Left, 0)
	assert.InDelta(t, 90, s.Figure.FiveHour.Left, 0)
	assert.True(t, s.Figure.FiveHour.Resets.IsZero())

	require.NoError(t, PostReport(context.Background(), sock, "bee", Report{}), "no figure yet is taken, and tells nothing")
	assert.Equal(t, Readable, b.Status("sub").State)

	for agent, want := range map[string]string{
		"stranger": `HTTP 404): no agent "stranger" on this node`,
		"ant":      "HTTP 409",
		"none":     "HTTP 409",
	} {
		assert.ErrorContains(t, PostReport(context.Background(), sock, agent, Report{Figure: &f}), want, agent)
	}
	bad := fig(120, 1)
	assert.ErrorContains(t, PostReport(context.Background(), sock, "bee", Report{Figure: &bad}), "HTTP 400")
}

// A report the node cannot read is refused, never half taken.
func TestAMalformedReportIsRefused(t *testing.T) {
	c := &clock{now: t0}
	b, _ := reportedBook(t, "", c)
	sock := serveReports(t, b, map[string]string{"bee": "sub"})
	client := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", sock)
	}}}
	for name, body := range map[string]string{
		"not json":      `{`,
		"no agent":      `{"called":true}`,
		"one window":    `{"agent":"bee","week":{"left":1}}`,
		"unknown field": `{"agent":"bee","weekly":{"left":1}}`,
	} {
		resp, err := client.Post("http://pao"+ReportPath, "application/json", strings.NewReader(body))
		require.NoError(t, err, name)
		_ = resp.Body.Close()
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, name)
	}
	assert.Equal(t, Unknown, b.Status("sub").State)
}

// A node that is not there is an error, not a hang.
func TestAReportToNoNodeFails(t *testing.T) {
	err := PostReport(context.Background(), filepath.Join(testdir.Short(t), "none.sock"), "bee", Report{})
	assert.Error(t, err)
}
