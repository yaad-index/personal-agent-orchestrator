package daemon

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

func TestTheSpawnCheckPrioritiesSecretsAndThresholdsSeeAReload(t *testing.T) {
	live := config.NewLive(&config.Config{Orchestrator: config.Orchestrator{
		Secrets:    []config.Secret{{Name: "s", Env: "S"}},
		Priorities: config.Priorities{Values: []config.Priority{{Name: "p0", Budget: config.BudgetExempt}, {Name: "p1", Budget: config.BudgetGated}}, Default: "p1"},
		Temp:       config.Temp{UnusedAfter: time.Minute, IdleAfter: time.Minute},
	}})
	orch := orchestrator(live.Orchestrator)
	check, prios, tags, th := compiledBackends().tempProfileCheck(orch), taskPriorities(orch), taskSecretTags(orch), tempThresholds(orch)
	p := core.Profile{Name: "t", Backend: "other", Inherit: []string{"instructions", "mcp", "skills", "settings", "memory"},
		Transcript: core.Transcript{Format: "claude-code"}}
	require.NoError(t, check(p))
	assert.Equal(t, "p1", prios().Default)
	assert.Empty(t, tags("s"))
	assert.Equal(t, time.Minute, th().IdleAfter)

	next := live.Orchestrator()
	next.ProfileDefaults.Tools.Disable = &[]string{"AskUserQuestion"}
	next.Priorities.Default = "p0"
	next.Secrets = []config.Secret{{Name: "s", Env: "S", Tags: []string{"vault"}}}
	next.Temp = config.Temp{UnusedAfter: time.Hour, IdleAfter: time.Hour}
	reloadTo(t, live, next)

	assert.ErrorContains(t, check(p), "with profile_defaults", "a spawn is checked against the defaults in effect")
	assert.Equal(t, "p0", prios().Default)
	assert.Equal(t, []string{"vault"}, tags("s"))
	assert.Equal(t, registry.Thresholds{UnusedAfter: time.Hour, IdleAfter: time.Hour}, th())
}
