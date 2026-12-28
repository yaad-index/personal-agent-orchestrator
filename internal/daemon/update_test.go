package daemon

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/nodeadmin"
)

func TestTheNodeThatComesBackTellsTheAgentWhatCameOfItsUpdateOnce(t *testing.T) {
	for _, tc := range []struct {
		name    string
		p       nodeadmin.PendingUpdate
		running string
		want    string
	}{
		{"done", nodeadmin.PendingUpdate{Agent: "admin", Tag: "pao-v1.1.0", Ran: true}, "pao-v1.1.0", "The node update to pao-v1.1.0 you asked for was done"},
		{"rolled back", nodeadmin.PendingUpdate{Agent: "admin", Tag: "pao-v1.1.0", Ran: true, Failed: "rolled back update: bad build"}, "pao-v1.0.0", "failed: rolled back update: bad build"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := UpdatePath(filepath.Join(t.TempDir(), "state"))
			require.NoError(t, nodeadmin.WriteUpdate(path, tc.p))
			var logs bytes.Buffer
			admin := &nodeadmin.Service{Version: tc.running, Log: slog.New(slog.NewTextHandler(&logs, nil))}
			told := map[string][]string{}
			tell := func(_ context.Context, agent, text string) { told[agent] = append(told[agent], text) }
			reportUpdate(t.Context(), path, admin, tell)
			require.Len(t, told["admin"], 1)
			assert.Contains(t, told["admin"][0], tc.want)
			assert.NoFileExists(t, path)
			reportUpdate(t.Context(), path, admin, tell)
			assert.Len(t, told["admin"], 1, "reported once")
		})
	}
}

func TestKeepUpdateKeepsItBeforeTheNodeIsAskedToStop(t *testing.T) {
	path := UpdatePath(filepath.Join(t.TempDir(), "state"))
	asked := false
	keep := keepUpdate(path, func() {
		_, ok, err := nodeadmin.ReadUpdate(path)
		assert.NoError(t, err)
		assert.True(t, ok, "kept before the stop is asked")
		asked = true
	})
	require.NoError(t, keep(nodeadmin.PendingUpdate{Agent: "admin", Tag: "pao-v1.1.0"}))
	assert.True(t, asked)
}

func TestTheOutcomeIsReportedOnlyOnceTheSupervisorLetsTheNodeReport(t *testing.T) {
	path := UpdatePath(filepath.Join(t.TempDir(), "state"))
	require.NoError(t, nodeadmin.WriteUpdate(path, nodeadmin.PendingUpdate{Agent: "admin", Tag: "pao-v1.1.0"}))
	admin := &nodeadmin.Service{Version: "pao-v1.1.0", Log: slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))}
	var told []string
	serving := func(context.Context) {
		assert.Empty(t, told, "nothing is reported before the node may report")
		require.NoError(t, nodeadmin.WriteUpdate(path, nodeadmin.PendingUpdate{Agent: "admin", Tag: "pao-v1.1.0", Ran: true}))
	}
	servingThenReport(t.Context(), serving, path, admin, func(_ context.Context, _, text string) { told = append(told, text) })
	require.Len(t, told, 1)
	assert.Contains(t, told[0], "was done", "the outcome the supervisor recorded is the one reported")
}
