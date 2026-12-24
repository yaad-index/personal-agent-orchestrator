package daemon

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress"
)

func TestAHostsKeyIsNeverATasks(t *testing.T) {
	file := filepath.Join(t.TempDir(), "key")
	require.NoError(t, os.WriteFile(file, []byte("PRIVATE KEY\n"), 0o600))
	o := config.Orchestrator{
		Secrets: []config.Secret{{Name: "web1-key", File: file}, {Name: "task", Env: "TASK_SECRET"}},
		Hosts:   map[string]action.Conn{"deploy@web1": {Key: "web1-key", KnownHosts: "web1 k"}},
	}
	has := taskHasSecret(fixed(o))
	assert.True(t, has("task"))
	assert.False(t, has("web1-key"), "a task naming a host's key is told there is no such secret")

	_, err := egress.ResolveSecret(o, map[string]string{"task": "t"})("web1-key")
	require.Error(t, err)
	assert.Equal(t, `no secret named "web1-key" is configured`, err.Error(), "never resolved into a run")
}
