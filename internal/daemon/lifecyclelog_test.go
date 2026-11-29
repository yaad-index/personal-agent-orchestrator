package daemon

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

// TestAFailedRestartSaysWhichStepFailedAndIsLogged restarts an agent whose
// second start exits at once: the answer says it was stopped and starting it
// again failed, and the node's log has it too (#285).
func TestAFailedRestartSaysWhichStepFailedAndIsLogged(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })

	var marker string
	n := startNodeWith(t, map[string]string{"bee": ""}, func(dir, _ string, cfg *config.Config) {
		marker = filepath.Join(dir, "started-once")
		cfg.Profiles[0].Startup.Command = `sh -c 'if [ -e ` + marker + ` ]; then exit 1; fi; touch ` + marker + `; echo "READY>"; exec sleep 300' sh`
	})
	ctx := context.Background()
	require.NoError(t, n.client.AgentAction(ctx, "bee", "start"))
	assert.NotContains(t, logs.String(), "an agent action failed", "a start that worked is not logged as failed")

	err := n.client.AgentAction(ctx, "bee", "restart")
	require.Error(t, err)
	assert.Contains(t, err.Error(), `restarting "bee": it was stopped, then starting it again failed`)
	assert.Contains(t, logs.String(), "an agent action failed")
	assert.Contains(t, logs.String(), "agent=bee action=restart")
	assert.Contains(t, logs.String(), "starting it again failed")
}
