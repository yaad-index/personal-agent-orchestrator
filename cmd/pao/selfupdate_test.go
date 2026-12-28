package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/nodeadmin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/update"
)

// Script builds run under a real update.Supervisor: each upgrades nothing as
// `config upgrade`, and as `run` says it serves (naming its record) on
// descriptor 3 and waits on 4.
const crashingBuild = "#!/bin/sh\n# crash\n[ \"$1\" = config ] && exit 0\necho 'listen: address in use' >&2\nexit 3\n"

// servingBuild serves, naming record as its update record, and stops once
// released.
func servingBuild(name, record string) string {
	return "#!/bin/sh\n# " + name + "\n[ \"$1\" = config ] && exit 0\necho \"serving " + record + "\" >&3\nexec 3>&-\ncat <&4 >/dev/null\nexit 0\n"
}

// stagingMark is the mark internal/update puts in a staging directory it
// made; a directory without it is never installed, recovered or removed.
const stagingMark = "pao self-update staging\n"

// stageScript is shell that stages build as release tag beside the running
// binary, as the node's Auto would, with the stage file state.
func stageScript(build, state string) string {
	return "mkdir \"$0.update\" && printf 'pao self-update staging\\n' > \"$0.update/owner\" && " +
		"printf '%s' '" + build + "' > \"$0.update/new\" && chmod 750 \"$0.update/new\" && " +
		"printf '%s' '" + state + "' > \"$0.update/state.json\""
}

// markStaging makes the staging directory beside binary as internal/update
// does, with its mark.
func markStaging(t *testing.T, binary string) {
	t.Helper()
	require.NoError(t, os.Mkdir(binary+".update", 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(binary+".update", "owner"), []byte(stagingMark), 0o600))
}

// selfNode is a node binary running build, its configuration and a real
// Supervisor for it.
func selfNode(t *testing.T, build string) (sup *update.Supervisor, binary string) {
	t.Helper()
	dir := t.TempDir()
	binary = filepath.Join(dir, "pao")
	conf := filepath.Join(dir, "pao.yaml")
	require.NoError(t, os.WriteFile(binary, []byte(build), 0o750))
	require.NoError(t, os.WriteFile(conf, []byte("node: n1\n"), 0o600))
	sup = &update.Supervisor{Args: []string{"run", conf}, Env: os.Environ(), Config: conf, ReadyWithin: 5 * time.Second}
	t.Cleanup(sup.Stop)
	return sup, binary
}

func TestARestoredBuildReadsTheSelfUpdateFailureWhereItSaysItRecords(t *testing.T) {
	// The build that staged the release ran with state directory A, though
	// the configuration on disk already names B, which the restart applies.
	// The release crashes, and the build put back serves with B: the
	// rollback must be recorded in B, under the pin, or that build stages
	// the failed release again on every start.
	const pin = "pao-v1.2.4"
	a, b := t.TempDir(), t.TempDir()
	sup, binary := selfNode(t, servingBuild("restored", filepath.Join(b, "node-update.json")))
	markStaging(t, binary)
	require.NoError(t, os.WriteFile(filepath.Join(binary+".update", "new"), []byte(crashingBuild), 0o750))
	state := fmt.Sprintf(`{"tag":%q,"state_dir":%q,"pin":%q,"from":"pao-v1.2.3"}`, pin, a, pin)
	require.NoError(t, os.WriteFile(filepath.Join(binary+".update", "state.json"), []byte(state), 0o600))
	record := filepath.Join(a, "node-update.json")
	sup.Record = record

	installUpdate(t.Context(), update.Install, record, binary, sup)
	require.True(t, sup.Running(), "the build put back serves")
	assert.NoDirExists(t, binary+".update")

	rec, err := update.ReadRecord(b)
	require.NoError(t, err)
	require.NotNil(t, rec.Last)
	assert.Equal(t, update.Outcome{From: "pao-v1.2.3", To: pin, At: rec.Last.At, Reason: rec.Last.Reason}, *rec.Last)
	assert.Contains(t, rec.Last.Reason, "rolled back update")
	assert.Equal(t, []string{pin}, rec.Failed)
	assert.Equal(t, map[string]string{pin: pin}, rec.FailedPins, "the pin the release was staged under is kept")
	rec, err = update.ReadRecord(a)
	require.NoError(t, err)
	assert.Nil(t, rec.Last, "nothing goes where the staging build recorded when the build that serves says where")

	// That build, configured with B and the same pin, does not stage the
	// failed release again.
	var tried []string
	au := &update.Auto{Running: "pao-v1.2.3", Pin: pin, Binary: binary, StateDir: b,
		Stage: func(_ context.Context, tag, _ string, _ update.Vet, _ update.Report) (*update.Staged, error) {
			tried = append(tried, tag)
			return nil, nil
		}}
	s, err := au.Once(t.Context())
	require.NoError(t, err)
	assert.Nil(t, s)
	assert.Empty(t, tried)
}

func TestTheSameSupervisorInstallsTheNodesNextSelfUpdate(t *testing.T) {
	// The serving build stages the next release itself (as its Auto would)
	// and hands it to its supervisor with ExitUpdate; Serve installs it and
	// supervises the new build, which reads its outcome where it records.
	dir := t.TempDir()
	record := filepath.Join(dir, "node-update.json")
	third := servingBuild("third", record)
	state := fmt.Sprintf(`{"tag":"pao-v1.2.4","state_dir":%q,"from":"pao-v1.2.3"}`, dir)
	second := "#!/bin/sh\n# second\n[ \"$1\" = config ] && exit 0\necho 'serving " + record + "' >&3\nexec 3>&-\ncat <&4 >/dev/null\n" +
		"[ -e \"$0.staged\" ] && exit 0\ntouch \"$0.staged\"\n" +
		stageScript(third, state) + " && exit 99\nexit 1\n"
	sup, binary := selfNode(t, second)
	require.NoError(t, sup.Restart(t.Context(), binary))

	done := make(chan int, 1)
	go func() {
		done <- sup.Serve(make(chan os.Signal), binary, func(ctx context.Context, record string) {
			installUpdate(ctx, update.Install, record, binary, sup)
		})
	}()
	select {
	case code := <-done:
		assert.Equal(t, 0, code, "the new build reported and stopped normally")
	case <-time.After(time.Minute):
		t.Fatal("the supervisor did not finish")
	}
	b, err := os.ReadFile(binary)
	require.NoError(t, err)
	assert.Equal(t, third, string(b), "the next release was installed by the same supervisor")
	rec, err := update.ReadRecord(dir)
	require.NoError(t, err)
	require.NotNil(t, rec.Last)
	assert.Equal(t, update.Outcome{From: "pao-v1.2.3", To: "pao-v1.2.4", Updated: true, At: rec.Last.At}, *rec.Last)
}

func TestAnAgentsUpdateDropsAReleaseTheNodeStagedOfItself(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "pao")
	require.NoError(t, os.WriteFile(binary, []byte("#!/bin/sh\n"), 0o750))
	markStaging(t, binary)
	require.NoError(t, os.WriteFile(filepath.Join(binary+".update", "new"), []byte("#!/bin/sh\n"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(binary+".update", "state.json"), []byte(`{"tag":"pao-v1.2.4"}`), 0o600))
	record := filepath.Join(dir, "node-update.json")
	require.NoError(t, nodeadmin.WriteUpdate(record, nodeadmin.PendingUpdate{Agent: "admin", Tag: "pao-v1.3.0"}))
	sup := &fakeSupervisor{record: record}
	var got string
	installUpdate(t.Context(), func(_ context.Context, tag, _ string, _ update.Lifecycle) error {
		got = tag
		assert.NoDirExists(t, binary+".update", "the staged release is out of the agent's update's way")
		sup.running = true
		return nil
	}, record, binary, sup)
	assert.Equal(t, "pao-v1.3.0", got, "the agent's update is the one installed")
}
