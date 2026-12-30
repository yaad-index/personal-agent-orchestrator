package daemon

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/update"
)

func TestSelfUpdateOutcomeIsReportedOnce(t *testing.T) {
	dir := t.TempDir()
	var told []string
	var levels []core.NoticeLevel
	notify := func(_ context.Context, n *core.Notice, text string) {
		told, levels = append(told, text), append(levels, n.Level)
	}
	require.NoError(t, update.RecordOutcome(dir, update.Outcome{From: "pao-v0.34.1", To: "pao-v0.35.0", Updated: true}))
	reportSelfUpdate(t.Context(), dir, notify)
	require.Equal(t, []string{"pao updated itself from pao-v0.34.1 to pao-v0.35.0."}, told)
	assert.Equal(t, []core.NoticeLevel{core.NoticeInfo}, levels, "an update that went through is info (ADR-0148)")

	reportSelfUpdate(t.Context(), dir, notify)
	assert.Len(t, told, 1, "a restart does not report it again")
}

func TestSelfUpdateRollbackIsReported(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, update.RecordOutcome(dir, update.Outcome{From: "pao-v0.34.1", To: "pao-v0.35.0", Reason: "rolled back update: start updated build: the build stopped before it served"}))
	var told []string
	var level core.NoticeLevel
	reportSelfUpdate(t.Context(), dir, func(_ context.Context, n *core.Notice, text string) { told, level = append(told, text), n.Level })
	require.Len(t, told, 1)
	assert.Equal(t, core.NoticeError, level, "an update that did not come back is an error (ADR-0148)")
	assert.Contains(t, told[0], "did not update itself from pao-v0.34.1 to pao-v0.35.0: rolled back update")
	assert.Contains(t, told[0], "will not try pao-v0.35.0 again automatically")
}

func TestSelfUpdaterIsOptIn(t *testing.T) {
	opts := Options{Self: "/opt/pao", ConfigPath: "/etc/pao.yaml", Version: "pao-v0.34.1"}
	notify := func(context.Context, string) {}
	assert.Nil(t, newNodeUpdates(config.SelfUpdate{Every: time.Hour}, t.TempDir(), opts, notify, nil).scheduled(t.Context()), "off unless the operator turns it on")
	assert.Nil(t, newNodeUpdates(config.SelfUpdate{Auto: true, Every: time.Hour}, t.TempDir(), Options{Version: "pao-v0.34.1"}, notify, nil).scheduled(t.Context()), "nothing to update with")
	a := newNodeUpdates(config.SelfUpdate{Auto: true, Every: time.Hour, Pin: "pao-v0.35.0"}, t.TempDir(), opts, notify, nil).scheduled(t.Context())
	require.NotNil(t, a)
	assert.Equal(t, "pao-v0.34.1", a.Running)
	assert.Equal(t, "pao-v0.35.0", a.Pin)
	assert.Equal(t, "/opt/pao", a.Binary)
	assert.Equal(t, time.Hour, a.Every)
	assert.NotNil(t, a.Check)
}

func TestSelfUpdaterWaitsForASupervisorThatInstallsWhatItStages(t *testing.T) {
	// A node a pre-#952 supervisor started (an agent's update to the first
	// supervised release, say) would hand a staged release back to be
	// started again as the same build, so it does not stage one, and asks
	// for the restart after which it supervises itself.
	opts := Options{Self: "/opt/pao", ConfigPath: "/etc/pao.yaml", Version: "pao-v0.35.0", LegacySupervisor: true}
	var told []string
	notify := func(_ context.Context, text string) { told = append(told, text) }
	assert.Nil(t, newNodeUpdates(config.SelfUpdate{Auto: true, Every: time.Hour}, t.TempDir(), opts, notify, nil).scheduled(t.Context()))
	require.Len(t, told, 1)
	assert.Contains(t, told[0], "Restart the pao service")

	told = nil
	assert.Nil(t, newNodeUpdates(config.SelfUpdate{Every: time.Hour}, t.TempDir(), opts, notify, nil).scheduled(t.Context()))
	assert.Empty(t, told, "nothing to say when the self-update is off")

	opts.LegacySupervisor = false
	assert.NotNil(t, newNodeUpdates(config.SelfUpdate{Auto: true, Every: time.Hour}, t.TempDir(), opts, notify, nil).scheduled(t.Context()))
	assert.Empty(t, told)
}
