package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/nodeadmin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/update"
)

// fakeSupervisor records when the build it started was released to report,
// and what the record it reads (serving, or record when that is empty) said
// then.
type fakeSupervisor struct {
	update.Lifecycle
	record   string
	serving  string
	released bool
	seen     nodeadmin.PendingUpdate
	seenOK   bool
}

func (f *fakeSupervisor) UpdateRecord() string {
	if f.serving != "" {
		return f.serving
	}
	return f.record
}

func (f *fakeSupervisor) Release() {
	f.released = true
	f.seen, f.seenOK, _ = nodeadmin.ReadUpdate(f.UpdateRecord())
}

func TestInstallUpdateRecordsHowTheInstallWentBeforeReleasingTheBuild(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		failed string
	}{
		{"installed", nil, ""},
		{"rolled back", errors.New("rolled back update: the build stopped before it served"), "rolled back update: the build stopped before it served"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			record := filepath.Join(dir, "state", "node-update.json")
			require.NoError(t, nodeadmin.WriteUpdate(record, nodeadmin.PendingUpdate{Agent: "admin", Tag: "pao-v1.1.0"}))
			sup := &fakeSupervisor{record: record}
			var got struct {
				tag, binary string
				node        update.Lifecycle
			}
			install := func(_ context.Context, tag, binary string, node update.Lifecycle) error {
				got.tag, got.binary, got.node = tag, binary, node
				assert.False(t, sup.released, "not released while installing")
				return tc.err
			}
			installUpdate(t.Context(), install, record, "/opt/pao", sup)
			assert.Equal(t, "pao-v1.1.0", got.tag)
			assert.Equal(t, "/opt/pao", got.binary)
			assert.Same(t, sup, got.node, "installed under the supervisor")
			require.True(t, sup.released)
			assert.True(t, sup.seen.Ran, "the outcome is recorded before the build reports it")
			assert.Equal(t, tc.failed, sup.seen.Failed)
		})
	}
}

func TestInstallUpdateRecordsTheOutcomeWhereTheBuildThatServesReadsIt(t *testing.T) {
	// The node ran with state directory A and kept the update there; the
	// configuration on disk moved it to B, so the build that serves names
	// B's record when it says it serves.
	for _, tc := range []struct {
		name   string
		err    error
		failed string
	}{
		{"installed", nil, ""},
		{"rolled back", errors.New("rolled back update: the build stopped before it served"), "rolled back update: the build stopped before it served"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			kept := filepath.Join(dir, "a", "node-update.json")
			serving := filepath.Join(dir, "b", "node-update.json")
			require.NoError(t, nodeadmin.WriteUpdate(kept, nodeadmin.PendingUpdate{Agent: "admin", Tag: "pao-v1.1.0"}))
			sup := &fakeSupervisor{record: kept}
			install := func(context.Context, string, string, update.Lifecycle) error {
				sup.serving = serving // the build that came up said it serves, naming B
				return tc.err
			}
			installUpdate(t.Context(), install, kept, "/opt/pao", sup)
			require.True(t, sup.released)
			require.True(t, sup.seenOK, "the build that serves finds the outcome where it reads it")
			assert.Equal(t, "admin", sup.seen.Agent)
			assert.Equal(t, "pao-v1.1.0", sup.seen.Tag)
			assert.True(t, sup.seen.Ran)
			assert.Equal(t, tc.failed, sup.seen.Failed)
			assert.NoFileExists(t, kept, "the record the update was kept at is retired, not left stale")
		})
	}
}

func TestInstallUpdateWithNothingKeptInstallsNothing(t *testing.T) {
	install := func(context.Context, string, string, update.Lifecycle) error {
		t.Fatal("nothing to install")
		return nil
	}
	sup := &fakeSupervisor{record: filepath.Join(t.TempDir(), "node-update.json")}
	installUpdate(t.Context(), install, sup.record, "/opt/pao", sup)
	assert.True(t, sup.released)
}

func TestConfigUpgradeLeavesACurrentConfigurationAsItIs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pao.yaml")
	require.NoError(t, os.WriteFile(path, []byte("orchestrator:\n  node: n1\n"), 0o600))
	var out bytes.Buffer
	require.NoError(t, ConfigUpgradeCmd{Path: path}.run(&out))
	assert.Empty(t, out.String())
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "orchestrator:\n  node: n1\n", string(b))
}
