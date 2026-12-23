package daemon

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/hostexec"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

func groupNames(gs []gate.Group) []string {
	var out []string
	for _, g := range gs {
		out = append(out, g.Name)
	}
	return out
}

func TestTheGateReadsTheSettingsOfTheConfigurationInEffect(t *testing.T) {
	before := &config.Config{Orchestrator: config.Orchestrator{
		Gate: config.Gate{AutoAllow: []string{"read"}, AskTimeout: time.Minute},
	}}
	live := config.NewLive(before)
	versions := perConfig(live, versionParts{reg: registry.New(), standing: &standingLink{}}.of)
	settings := func() gate.Settings { return versions().gate }
	s := settings()
	assert.Equal(t, map[gate.Risk]bool{gate.RiskRead: true}, s.AutoAllow)
	assert.Equal(t, time.Minute, s.AskTimeout)
	assert.NotContains(t, groupNames(s.Groups), "ops/restart")
	require.NotEmpty(t, s.Groups)
	assert.Same(t, &s.Groups[0], &settings().Groups[0], "made once for a configuration, not at every call")

	after := &config.Config{Orchestrator: config.Orchestrator{
		Gate: config.Gate{AskTimeout: 2 * time.Minute, Exec: config.ExecCaps{Timeout: time.Second, MaxOutput: 7, Concurrent: 3}},
		Tags: map[string]config.Bundle{"ops": {Groups: map[string]config.DangerGroup{"restart": {Level: "red", Commands: []string{"systemctl"}}}}},
	}}
	require.True(t, live.Replace(before, after))
	s = settings()
	assert.Empty(t, s.AutoAllow)
	assert.Equal(t, 2*time.Minute, s.AskTimeout)
	assert.Contains(t, groupNames(s.Groups), "ops/restart", "a tag's group a reload added")

	assert.Equal(t, hostexec.Caps{Timeout: time.Second, MaxOutput: 7, Concurrent: 3}, execCaps(live)())
	assert.Contains(t, launchFor(live, "/bin/pao", "/home/a")().Hook, "--within=2m30s", "an agent starting now waits by the ask timeout in effect")
}
