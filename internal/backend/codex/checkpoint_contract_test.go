//go:build linux && contract && spike

package codex

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/statefile"
)

// Only the synthetic launch configuration crosses the process boundary.
// Neither process sends a PID, start time, socket inode or rollout ID.
type restartFixture struct {
	Profile                                     core.Profile
	PAO, Native, Socket, PIDFile, Lease, Record string
	Server, URL, Hook                           string
	Timeout                                     int
}

func (m *managedTrial) checkRestart(t *testing.T, p core.Profile) {
	t.Helper()
	record := filepath.Join(t.TempDir(), "writer")
	require.True(t, m.rememberWriter(t.Context(), p, m.owner, record))
	f := restartFixture{
		Profile: p, PAO: m.pao, Native: m.native, Socket: m.socket, PIDFile: m.owner.pidFile,
		Lease: m.lease, Record: record, Server: m.config.server, URL: m.config.url,
		Hook: m.gate.command, Timeout: m.gate.timeout,
	}
	var input bytes.Buffer
	require.NoError(t, json.NewEncoder(&input).Encode(f))
	bin, err := os.Executable()
	require.NoError(t, err)
	cmd := exec.CommandContext(t.Context(), bin, "-test.run=^TestRecheckWriterProcess$")
	cmd.Env = []string{"PAO_TEST_RECHECK=1", "HOME=" + t.TempDir(), "GORACE=atexit_sleep_ms=0"}
	cmd.Stdin = &input
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", output)
	require.Contains(t, string(output), "writer verified")
}

func TestRecheckWriterProcess(t *testing.T) {
	if os.Getenv("PAO_TEST_RECHECK") != "1" {
		return
	}
	var f restartFixture
	require.NoError(t, json.NewDecoder(os.Stdin).Decode(&f))
	stat := func(path string) os.FileInfo {
		info, err := os.Stat(path)
		require.NoError(t, err)
		return info
	}
	w := writerPeer{workerPeer: workerPeer{pidFile: f.PIDFile, native: stat(f.Native), pao: stat(f.PAO)}, lease: writerLease{path: f.Lease, dir: stat(f.Lease)}}
	g := gateInspection{socket: f.Socket, config: workerConfig{server: f.Server, url: f.URL, binary: f.Native}, gate: gateHook{command: f.Hook, timeout: f.Timeout}, account: fixtureWorkerAccount}
	missing := f.Record + ".missing"
	require.False(t, g.recheckWriter(t.Context(), f.Profile, &w, missing))
	require.NoFileExists(t, missing)
	link := f.Record + ".link"
	require.NoError(t, os.Symlink(f.Record, link))
	require.False(t, g.recheckWriter(t.Context(), f.Profile, &w, link))
	other := f.Profile
	other.User = "bob"
	require.False(t, g.recheckWriter(t.Context(), other, &w, f.Record))
	require.Zero(t, w.bound)
	require.Nil(t, g.bound)
	require.True(t, g.recheckWriter(t.Context(), f.Profile, &w, f.Record))
	require.NotEmpty(t, g.rollout)
	require.True(t, g.verify(t.Context(), f.Profile.Workdir))
	old := w
	old.bound[0].start++
	stale := f.Record + ".stale"
	require.NoError(t, statefile.Write(stale, g.writerStamp(f.Profile, &old)))
	require.False(t, g.recheckWriter(t.Context(), f.Profile, &w, stale))
	require.True(t, g.recheckWriter(t.Context(), f.Profile, &w, f.Record))
	fmt.Println("writer verified")
}
