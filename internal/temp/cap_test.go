package temp

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

func TestLaunchLimit(t *testing.T) {
	m := Manager{Registry: registry.New(), MaxAgents: func(string) uint { return 1 }}
	add := func(name, account string) error {
		return m.registerLaunch(core.Profile{Name: name, Account: account}, registry.TempInfo{})
	}
	require.NoError(t, add("a", "first"))
	_, state, found := m.Registry.Lookup("a")
	require.True(t, found)
	require.Equal(t, core.Stopped, state)
	err := add("b", "first")
	require.ErrorIs(t, err, core.ErrUnavailable)
	require.ErrorContains(t, err, `account "first" is at its agent limit (stopped agents: a)`)
	require.NoError(t, add("c", "second"))
	require.NoError(t, m.Registry.Remove("a"))
	require.NoError(t, add("b", "first"))
}
