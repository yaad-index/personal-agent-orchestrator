package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/defaultagent"
)

// pao finishes, as it starts, a change of a channel's owner whose clearing a
// claim did not finish: it clears what the former owner set on the channel and
// forgets the change (ADR-0128 point 3).
func TestPaoFinishesAnUnfinishedChangeOfOwnerAsItStarts(t *testing.T) {
	t.Setenv("PAO_TEST_BOT_CRED", "s3cret")
	built := make(chan *botFake, 1)
	n := startNodeWith(t, map[string]string{"bee": ""}, func(_, _ string, cfg *config.Config) {
		withChannel(cfg)
		state := cfg.Orchestrator.StateDir
		defaults, err := defaultagent.Open(filepath.Join(state, defaultsFile))
		require.NoError(t, err)
		_, err = defaults.Set("chat", "bee")
		require.NoError(t, err)
		was := cfg.Orchestrator.Channels[0]
		cfg.Orchestrator.Channels[0].Owner = "bob"
		b, err := json.Marshal([]ownerChange{{Was: was, Owner: "bob"}})
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(state, ownerChangesFile), b, 0o600))
	}, func(o *Options) { o.Adapters = fakeTable(built) })
	theBot(t, built)

	defaults, err := defaultagent.Open(filepath.Join(n.stateDir, defaultsFile))
	require.NoError(t, err)
	assert.Empty(t, defaults.Document().Defaults, "what alice set on the channel before bob took it is cleared")
	pending, err := (&ownerChanges{path: filepath.Join(n.stateDir, ownerChangesFile)}).read()
	require.NoError(t, err)
	assert.Empty(t, pending, "and the change is forgotten")
}
