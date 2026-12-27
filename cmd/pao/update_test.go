package main

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/nodeadmin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/update"
)

func TestInstallUpdateRecordsHowTheInstallWent(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		failed string
	}{
		{"installed", nil, ""},
		{"rolled back", errors.New("rolled back update: the build failed its start check"), "rolled back update: the build failed its start check"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			record := filepath.Join(dir, "state", "node-update.json")
			require.NoError(t, nodeadmin.WriteUpdate(record, nodeadmin.PendingUpdate{Agent: "admin", Tag: "pao-v1.1.0"}))
			var got struct {
				tag, binary string
				node        update.Lifecycle
			}
			install := func(_ context.Context, tag, binary string, node update.Lifecycle) error {
				got.tag, got.binary, got.node = tag, binary, node
				return tc.err
			}
			installUpdate(t.Context(), install, record, "/opt/pao", "/etc/pao.yaml", []string{"A=1"})
			assert.Equal(t, "pao-v1.1.0", got.tag)
			assert.Equal(t, "/opt/pao", got.binary)
			assert.Equal(t, update.StartCheck{Config: "/etc/pao.yaml", Env: []string{"A=1"}}, got.node, "the new build is checked against the node's configuration")
			p, ok, err := nodeadmin.ReadUpdate(record)
			require.NoError(t, err)
			require.True(t, ok)
			assert.True(t, p.Ran)
			assert.Equal(t, tc.failed, p.Failed)
		})
	}
}

func TestInstallUpdateWithNothingKeptInstallsNothing(t *testing.T) {
	install := func(context.Context, string, string, update.Lifecycle) error {
		t.Fatal("nothing to install")
		return nil
	}
	installUpdate(t.Context(), install, filepath.Join(t.TempDir(), "node-update.json"), "/opt/pao", "/etc/pao.yaml", nil)
}
