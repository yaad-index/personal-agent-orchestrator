package egress_test

import (
	"context"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/egresstest"
)

func TestContract(t *testing.T) {
	egresstest.Run(t, func(_ *testing.T, f egresstest.Fixture) core.Connectivity {
		return &egress.Driver{
			Dir:           f.Dir,
			Secrets:       f.Secrets,
			Log:           slog.New(slog.NewTextHandler(f.Log, &slog.HandlerOptions{Level: slog.LevelDebug})),
			Dial:          f.Dial,
			UpstreamRoots: f.UpstreamRoots,
			SystemBundle:  f.SystemBundle,
		}
	})
}

func TestAnAgentsEgressIsServedAgainInTheDirectoryItWasLeft(t *testing.T) {
	dir, err := os.MkdirTemp("", "eg")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	d := &egress.Driver{Dir: dir}
	ctx := context.Background()
	pol := core.EgressPolicy{Pass: []string{"api.model.example"}}

	_, err = d.Reopen(ctx, "a", pol)
	require.Error(t, err, "nothing was left to serve again")
	assert.NoDirExists(t, filepath.Join(dir, "a"))

	first, err := d.Open(ctx, "a", pol)
	require.NoError(t, err)
	// The node stops: its proxy with it, its directory left behind with the
	// proxy's socket in it, as a process that ends leaves them.
	require.NoError(t, d.Close("a"))
	require.NoError(t, os.Mkdir(filepath.Dir(first.Socket), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(first.Socket), "kept"), nil, 0o600))
	stale, err := net.Listen("unix", first.Socket)
	require.NoError(t, err)
	stale.(*net.UnixListener).SetUnlinkOnClose(false)
	require.NoError(t, stale.Close())
	before, err := os.Stat(filepath.Dir(first.Socket))
	require.NoError(t, err)

	again, err := d.Reopen(ctx, "a", pol)
	require.NoError(t, err)
	t.Cleanup(func() { _ = d.Close("a") })
	assert.Equal(t, first.Socket, again.Socket, "at the socket the agent already knew")
	after, err := os.Stat(filepath.Dir(again.Socket))
	require.NoError(t, err)
	assert.True(t, os.SameFile(before, after), "in the same directory, not one made anew")
	assert.FileExists(t, filepath.Join(filepath.Dir(again.Socket), "kept"))
	c, err := net.Dial("unix", again.Socket)
	require.NoError(t, err, "served")
	_ = c.Close()

	_, err = d.Reopen(ctx, "a", pol)
	assert.Error(t, err, "not twice")
}

func TestAnEgressThatInjectsIsNotServedAgain(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, "a"), 0o700))
	d := &egress.Driver{Dir: dir}
	_, err := d.Reopen(context.Background(), "a", core.EgressPolicy{Inject: []core.InjectRule{{Secret: "s", Hosts: []string{"h.example"}, Env: "T"}}})
	assert.ErrorContains(t, err, "cannot be served again")
	assert.DirExists(t, filepath.Join(dir, "a"))
}

func TestAnEgressThatCannotBeOpenedSaysWhy(t *testing.T) {
	// a socket's path longer than a Unix socket's may be
	dir := filepath.Join(t.TempDir(), strings.Repeat("d", 100))
	require.NoError(t, os.MkdirAll(dir, 0o700))
	d := &egress.Driver{Dir: dir}
	_, err := d.Open(context.Background(), "a", core.EgressPolicy{Pass: []string{"h.example"}})
	require.Error(t, err)
	assert.NoDirExists(t, filepath.Join(dir, "a"), "what was made for it is removed")
}
