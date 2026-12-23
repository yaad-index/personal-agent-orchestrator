//go:build linux && contract && spike

package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/statefile"
)

// Only the synthetic launch configuration crosses the process boundary.
// Neither process sends a PID, start time, socket inode or rollout ID.
type WriterFixture struct {
	Tmux, Stage                                 string
	Profile                                     core.Profile
	PAO, Native, Socket, PIDFile, Lease, Record string
	Server, URL, Hook                           string
	Timeout                                     int
}

func (m *managedTrial) checkRestart(t *testing.T, p core.Profile) {
	t.Helper()
	// The preceding gate test removes executable access for its last call.
	require.NoError(t, os.Chmod(m.pao, 0700))
	record := filepath.Join(t.TempDir(), "writer")
	require.True(t, m.rememberWriter(t.Context(), p, m.owner, record))
	f := WriterFixture{
		Profile: p, PAO: m.pao, Native: m.native, Socket: m.socket, PIDFile: m.owner.pidFile,
		Lease: m.lease, Record: record, Server: m.config.server, URL: m.config.url,
		Hook: m.gate.command, Timeout: m.gate.timeout,
	}
	f.Tmux = contractSocket()
	f.run(t, "TestRecheckWriterProcess", "writer verified")
	for _, phase := range []string{"adopt", "resume", "reject"} {
		f.Stage = phase
		f.run(t, "TestWriterDaemonProcess", "daemon verified")
	}
	require.True(t, m.recheckWriter(t.Context(), p, m.owner, record))
}

func (f WriterFixture) run(t *testing.T, name, marker string) {
	t.Helper()
	var input bytes.Buffer
	require.NoError(t, json.NewEncoder(&input).Encode(f))
	bin, err := os.Executable()
	require.NoError(t, err)
	cmd := exec.CommandContext(t.Context(), bin, "-test.timeout=30s", "-test.run=^"+name+"$")
	cmd.Env = []string{"PAO_TEST_RECHECK=1", "HOME=" + os.Getenv("HOME"), "PATH=" + os.Getenv("PATH"), "GORACE=atexit_sleep_ms=0"}
	cmd.Stdin = &input
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s %s: %s", name, f.Stage, output)
	require.Contains(t, string(output), marker)
}

func TestRecheckWriterProcess(t *testing.T) {
	if os.Getenv("PAO_TEST_RECHECK") != "1" {
		return
	}
	var f WriterFixture
	require.NoError(t, json.NewDecoder(os.Stdin).Decode(&f))
	g, w := f.inspection(t)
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

func (f WriterFixture) inspection(t *testing.T) (gateInspection, writerPeer) {
	t.Helper()
	stat := func(path string) os.FileInfo {
		info, err := os.Stat(path)
		require.NoError(t, err)
		return info
	}
	w := writerPeer{workerPeer: workerPeer{pidFile: f.PIDFile, native: stat(f.Native), pao: stat(f.PAO)}, lease: writerLease{path: f.Lease, dir: stat(f.Lease)}}
	g := gateInspection{socket: f.Socket, config: workerConfig{server: f.Server, url: f.URL, binary: f.Native}, gate: gateHook{command: f.Hook, timeout: f.Timeout}, account: fixtureWorkerAccount}
	return g, w
}

// The trial installs only the writer's readiness check. All control,
// adoption and delivery decisions are made by the running daemon.
func (f WriterFixture) Driver(t *testing.T, ctx context.Context) backend.Adapter {
	g, w := f.inspection(t)
	return &trialWriter{ready: func(p core.Profile) bool { return g.recheckWriter(ctx, p, &w, f.Record) }}
}

type trialWriter struct {
	Adapter
	mu    sync.Mutex
	ready func(core.Profile) bool
}

func (d *trialWriter) Ready(p core.Profile, _ backend.Launch) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.ready(p)
}
