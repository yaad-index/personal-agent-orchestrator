package proxy_test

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
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/egresstest"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/proxy"
	"github.com/yaad-index/personal-agent-orchestrator/internal/metrics"
	"github.com/yaad-index/personal-agent-orchestrator/internal/testdir"
)

func TestContract(t *testing.T) {
	filled, refused := metrics.EgressSubstitutions.Value(), metrics.EgressRefused.Value("placeholder")
	t.Cleanup(func() {
		if t.Skipped() {
			// A contract skipped before it ran counted nothing.
			return
		}
		// The contract fills secrets and refuses foreign placeholders; both
		// are counted, never named (ADR-0156).
		assert.Greater(t, metrics.EgressSubstitutions.Value(), filled)
		assert.Greater(t, metrics.EgressRefused.Value("placeholder"), refused)
	})
	egresstest.Run(t, func(_ *testing.T, f egresstest.Fixture) core.Connectivity {
		return &proxy.Driver{
			Dir:           f.Dir,
			Secrets:       f.Secrets,
			Log:           slog.New(slog.NewTextHandler(f.Log, &slog.HandlerOptions{Level: slog.LevelDebug})),
			LookupNetIP:   egresstest.LookupPublic,
			Dial:          f.Dial,
			UpstreamRoots: f.UpstreamRoots,
			SystemBundle:  f.SystemBundle,
			Carries:       f.Carries,
			Answered:      f.Answered,
		}
	})
}

func TestAnAgentsEgressIsServedAgainInTheDirectoryItWasLeft(t *testing.T) {
	dir := testdir.Short(t)
	d := &proxy.Driver{Dir: dir}
	ctx := context.Background()
	pol := core.EgressPolicy{Pass: []string{"api.model.example"}}

	_, err := d.Reopen(ctx, "a", pol)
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

// TestAnEgressThatInjectsIsServedAgainWithItsPlaceholdersAndTrust pins
// ADR-0109 across a restart: a standing agent's variables and trust were set
// at its launch, so the run served again keeps them.
func TestAnEgressThatInjectsIsServedAgainWithItsPlaceholdersAndTrust(t *testing.T) {
	dir := testdir.Short(t)
	pol := core.EgressPolicy{Inject: []core.InjectRule{{Secret: "s", Hosts: []string{"h.example"}, Env: "T"}}}
	first, err := (&proxy.Driver{Dir: dir, SystemBundle: os.DevNull}).Open(context.Background(), "a", pol)
	require.NoError(t, err)
	caBefore, err := os.ReadFile(filepath.Join(dir, "a", "ca.pem"))
	require.NoError(t, err)
	info, err := os.Stat(filepath.Join(dir, "a", "ca-key.pem"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "the authority's key is its owner's alone")

	// The node restarts: a new driver serves the run again in its directory.
	d := &proxy.Driver{Dir: dir, SystemBundle: os.DevNull}
	again, err := d.Reopen(context.Background(), "a", pol)
	require.NoError(t, err)
	t.Cleanup(func() { _ = d.Close("a") })
	assert.Equal(t, envOf(first.Env)["T"], envOf(again.Env)["T"], "the placeholder its variable holds")
	caAfter, err := os.ReadFile(filepath.Join(dir, "a", "ca.pem"))
	require.NoError(t, err)
	assert.Equal(t, caBefore, caAfter, "the trust it already has")

	other := core.EgressPolicy{Inject: []core.InjectRule{{Secret: "s", Hosts: []string{"h.example", "h2.example"}, Env: "T"}}}
	d2 := &proxy.Driver{Dir: dir, SystemBundle: os.DevNull}
	require.NoError(t, d.Close("a"))
	require.NoError(t, os.Mkdir(filepath.Join(dir, "a"), 0o700))
	_, err = d2.Reopen(context.Background(), "a", other)
	require.NoError(t, err, "a run whose kept trust no longer fits is given a new one")
	t.Cleanup(func() { _ = d2.Close("a") })
}

func envOf(env []string) map[string]string {
	m := map[string]string{}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		m[k] = v
	}
	return m
}

func TestAnEgressThatCannotBeOpenedSaysWhy(t *testing.T) {
	// a socket's path longer than a Unix socket's may be
	dir := filepath.Join(t.TempDir(), strings.Repeat("d", 100))
	require.NoError(t, os.MkdirAll(dir, 0o700))
	d := &proxy.Driver{Dir: dir}
	_, err := d.Open(context.Background(), "a", core.EgressPolicy{Pass: []string{"h.example"}})
	require.Error(t, err)
	assert.NoDirExists(t, filepath.Join(dir, "a"), "what was made for it is removed")
}

// TestAnOpenEgressIsServedAgainAtTheSameAddress pins ADR-0109 across a
// restart for an agent that is not confined: its HTTPS_PROXY was set at its
// launch, so the run served again listens where it points.
func TestAnOpenEgressIsServedAgainAtTheSameAddress(t *testing.T) {
	dir := testdir.Short(t)
	pol := core.EgressPolicy{Open: true, Inject: []core.InjectRule{{Secret: "s", Hosts: []string{"h.example"}, Env: "T"}}}
	first := &proxy.Driver{Dir: dir, SystemBundle: os.DevNull}
	eg, err := first.Open(context.Background(), "a", pol)
	require.NoError(t, err)
	addr := envOf(eg.Env)["HTTPS_PROXY"]
	// The node stops: its listener goes, its directory stays.
	d := &proxy.Driver{Dir: dir, SystemBundle: os.DevNull}
	require.NoError(t, first.Close("a"))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "a"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a", "addr"), []byte(strings.TrimPrefix(addr, "http://")), 0o600))
	again, err := d.Reopen(context.Background(), "a", pol)
	require.NoError(t, err)
	t.Cleanup(func() { _ = d.Close("a") })
	assert.Equal(t, addr, envOf(again.Env)["HTTPS_PROXY"], "where the agent's variable already points")
	c, err := net.Dial("tcp", strings.TrimPrefix(addr, "http://"))
	require.NoError(t, err, "served")
	_ = c.Close()

	// A port taken meanwhile is an error, not a silent move.
	blocker, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = blocker.Close() })
	require.NoError(t, d.Close("a"))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "a"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a", "addr"), []byte(blocker.Addr().String()), 0o600))
	_, err = d.Reopen(context.Background(), "a", pol)
	assert.Error(t, err)
}

// TestAnAgentHoldsOnlyThePlaceholdersItStartedWith pins Holds across a
// restart: a secret added to the agent's policy since it started has a
// placeholder its process never had, unless it shares a variable whose
// placeholder the process does hold, and a later restart does not count it
// as held either.
func TestAnAgentHoldsOnlyThePlaceholdersItStartedWith(t *testing.T) {
	dir := testdir.Short(t)
	first := &proxy.Driver{Dir: dir, SystemBundle: os.DevNull}
	_, err := first.Open(context.Background(), "a", core.EgressPolicy{Inject: []core.InjectRule{{Secret: "s", Hosts: []string{"h.example"}, Env: "T"}}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = first.Close("a") })
	assert.True(t, first.Holds("a", "s"), "a secret it started with")
	assert.False(t, first.Holds("a", "s2"))
	assert.False(t, first.Holds("b", "s"), "an agent with no egress holds none")

	grown := core.EgressPolicy{Inject: []core.InjectRule{
		{Secret: "s", Hosts: []string{"h.example"}, Env: "T"},
		{Secret: "s2", Hosts: []string{"h2.example"}, Env: "T2"},
		{Secret: "s3", Hosts: []string{"h3.example"}, Env: "T", Tags: []string{"other"}},
	}}
	for range 2 {
		d := &proxy.Driver{Dir: dir, SystemBundle: os.DevNull}
		_, err = d.Reopen(context.Background(), "a", grown)
		require.NoError(t, err)
		t.Cleanup(func() { _ = d.Close("a") })
		assert.True(t, d.Holds("a", "s"), "the placeholder kept from its start")
		assert.True(t, d.Holds("a", "s3"), "a secret sharing a variable whose placeholder it holds")
		assert.False(t, d.Holds("a", "s2"), "a secret added since it started, whose variable it was never given")
		// The node restarts again without the process: the directory is left.
	}
}
