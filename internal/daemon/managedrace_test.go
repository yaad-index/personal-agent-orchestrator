package daemon

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

// A sync can install a new managed file between a channel change's read and
// its write. The change is then made again to what the sync installed, so a
// channel the sync added is kept: a delete removes only its own channel.
func TestAChannelDeleteKeepsAChannelASyncAddedUnderIt(t *testing.T) {
	pao, mf := channelNode(t, true)
	ctx := context.Background()
	a := channelAPI(t, pao, nil)
	require.NoError(t, putIdentified(ctx, a, uiChannel(2, "ui", "free1")))
	before, err := os.ReadFile(mf)
	require.NoError(t, err)
	// What the sync installs: ui and another channel.
	require.NoError(t, putIdentified(ctx, channelAPI(t, pao, nil), uiChannel(3, "other", "free2")))
	synced, err := os.ReadFile(mf)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(mf, before, 0o600))

	writes := 0
	a.nb.Own = func(file string, content []byte, message string, write func() error) error {
		if writes == 0 {
			// The sync, holding the folder's lock, goes first.
			require.NoError(t, os.WriteFile(file, synced, 0o600))
		}
		writes++
		return write()
	}
	require.NoError(t, a.Delete(ctx, "ui", ""))
	assert.Equal(t, 2, writes, "made again to what the sync installed")

	cfg, err := config.Load(pao)
	require.NoError(t, err)
	var names []string
	for _, c := range cfg.Orchestrator.Channels {
		names = append(names, c.Name)
	}
	assert.Equal(t, []string{"mine", "other"}, names, "the sync's channel kept, ui deleted")
}

// A route change pao saves replaces its section of the managed file only
// while the file still holds what pao last read or wrote there: one a sync or
// a hand edit changed since is refused, and the file is left as it is.
func TestARouteChangeToASectionChangedSinceItWasReadIsRefused(t *testing.T) {
	pao, mf := channelNode(t, true)
	require.NoError(t, os.WriteFile(mf, []byte("routes:\n  streams:\n    a1:\n      channel: mine\n"), 0o600))
	cfg, err := config.Load(pao)
	require.NoError(t, err)
	s, err := routingFiles(cfg, pao, config.Loader{}).streams()
	require.NoError(t, err)

	require.NoError(t, s.save(map[string]savedStream{"a1": {Channel: "mine"}, "a2": {Channel: "mine"}}))
	require.NoError(t, s.save(map[string]savedStream{"a2": {Channel: "mine"}}), "pao's own last write is what it read")
	require.NoError(t, s.save(map[string]savedStream{}), "an empty section written and read back is the same")
	require.NoError(t, s.save(map[string]savedStream{"a3": {Channel: "mine"}}))

	// A sync installs other streams.
	synced := "routes:\n  streams:\n    a9:\n      channel: mine\n"
	require.NoError(t, os.WriteFile(mf, []byte(synced), 0o600))
	err = s.save(map[string]savedStream{"a3": {Channel: "mine"}, "a4": {Channel: "mine"}})
	require.ErrorIs(t, err, ErrRoutesChanged)
	assert.Contains(t, err.Error(), "routes.streams")
	b, err := os.ReadFile(mf)
	require.NoError(t, err)
	assert.Equal(t, synced, string(b), "the sync's streams are kept")
}
