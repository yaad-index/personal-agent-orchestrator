package registry

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/metrics"
)

func TestTheLifecycleIsCountedByProfileAccountAndBackend(t *testing.T) {
	r := New()
	labels := func(event string) float64 {
		return metrics.AgentLifecycle.Value(event, "metrics-test-profile", "metrics-test-account", "metrics-test-backend")
	}
	base := map[string]float64{}
	for _, e := range []string{EventSpawned, EventStarted, EventStopped, EventRemoved, EventAdopted} {
		base[e] = labels(e)
	}
	p := core.Profile{Name: "one-off-x1", Account: "metrics-test-account", Backend: "metrics-test-backend"}
	require.NoError(t, r.AddTemp(p, TempInfo{Created: time.Now(), Profile: "metrics-test-profile"}))
	require.NoError(t, r.SetState(p.Name, core.Running))
	require.NoError(t, r.SetState(p.Name, core.Running), "already running")
	require.NoError(t, r.SetState(p.Name, core.Stopped))
	require.NoError(t, r.Adopt(p.Name))
	require.NoError(t, r.Remove(p.Name))

	assert.Equal(t, 1.0, labels(EventSpawned)-base[EventSpawned])
	assert.Equal(t, 1.0, labels(EventStarted)-base[EventStarted])
	assert.Equal(t, 1.0, labels(EventAdopted)-base[EventAdopted])
	assert.Equal(t, 2.0, labels(EventStopped)-base[EventStopped], "stopped once, and removed while running")
	assert.Equal(t, 1.0, labels(EventRemoved)-base[EventRemoved])
}
