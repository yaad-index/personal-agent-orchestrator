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
// then. Restart starts the build in place, which names startAs (when set) as
// its record.
type fakeSupervisor struct {
	update.Lifecycle
	record   string
	serving  string
	running  bool
	startAs  string
	started  []string
	released bool
	seen     nodeadmin.PendingUpdate
	seenOK   bool
}

func (f *fakeSupervisor) Running() bool { return f.running }

func (f *fakeSupervisor) Restart(_ context.Context, binary string) error {
	f.started = append(f.started, binary)
	f.running = true
	if f.startAs != "" {
		f.serving = f.startAs
	}
	return nil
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
				sup.running = true // the new build, or the restored one, serves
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
				sup.running = true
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

func TestInstallUpdateKeepsTheRecordWhenTheBuildThatServesReachesItByAnotherPath(t *testing.T) {
	// The build that serves names B, a symbolic link to state directory A
	// that the update was kept in: the two paths are one record.
	dir := t.TempDir()
	a := filepath.Join(dir, "a")
	require.NoError(t, os.MkdirAll(a, 0o700))
	b := filepath.Join(dir, "b")
	require.NoError(t, os.Symlink(a, b))
	kept := filepath.Join(a, "node-update.json")
	serving := filepath.Join(b, "node-update.json")
	require.NoError(t, nodeadmin.WriteUpdate(kept, nodeadmin.PendingUpdate{Agent: "admin", Tag: "pao-v1.1.0"}))
	sup := &fakeSupervisor{record: kept}
	install := func(context.Context, string, string, update.Lifecycle) error {
		sup.serving, sup.running = serving, true
		return nil
	}
	installUpdate(t.Context(), install, kept, "/opt/pao", sup)
	require.True(t, sup.released)
	require.True(t, sup.seenOK, "the build that serves finds the outcome where it reads it")
	assert.True(t, sup.seen.Ran)
	p, ok, err := nodeadmin.ReadUpdate(serving)
	require.NoError(t, err)
	require.True(t, ok, "the outcome is still there after release, for the build to report")
	assert.True(t, p.Ran)
}

func TestInstallUpdateThatFailsBeforeAnyBuildStartsRecordsTheOutcomeWhereTheBuildInPlaceReadsIt(t *testing.T) {
	// The download fails, so no build was started; the build in place is
	// started under the supervisor, names B, and finds the failure there.
	dir := t.TempDir()
	kept := filepath.Join(dir, "a", "node-update.json")
	serving := filepath.Join(dir, "b", "node-update.json")
	require.NoError(t, nodeadmin.WriteUpdate(kept, nodeadmin.PendingUpdate{Agent: "admin", Tag: "pao-v1.1.0"}))
	sup := &fakeSupervisor{record: kept, startAs: serving}
	install := func(context.Context, string, string, update.Lifecycle) error {
		return errors.New("download pao-v1.1.0: checksum mismatch")
	}
	installUpdate(t.Context(), install, kept, "/opt/pao", sup)
	assert.Equal(t, []string{"/opt/pao"}, sup.started, "the build in place is started under the supervisor")
	require.True(t, sup.released)
	require.True(t, sup.seenOK, "the build that serves finds the outcome where it reads it")
	assert.True(t, sup.seen.Ran)
	assert.Equal(t, "download pao-v1.1.0: checksum mismatch", sup.seen.Failed)
	assert.NoFileExists(t, kept, "the record the update was kept at is retired")
}

func TestInstallUpdateWithABuildServingStartsNoOther(t *testing.T) {
	record := filepath.Join(t.TempDir(), "node-update.json")
	require.NoError(t, nodeadmin.WriteUpdate(record, nodeadmin.PendingUpdate{Agent: "admin", Tag: "pao-v1.1.0"}))
	sup := &fakeSupervisor{record: record}
	install := func(context.Context, string, string, update.Lifecycle) error {
		sup.running = true
		return nil
	}
	installUpdate(t.Context(), install, record, "/opt/pao", sup)
	assert.Empty(t, sup.started)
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
