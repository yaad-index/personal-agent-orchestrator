//go:build linux && contract && spike

package codex

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/stretchr/testify/require"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/confine"
)

func TestManagedConfiguredGate(t *testing.T) {
	planPrerequisites(t)
	bin := os.Getenv("PAO_TEST_CODEX_BIN")
	if bin == "" {
		t.Skip("requires native Codex executable")
	}
	if _, err := os.Lstat(fmt.Sprintf("/tmp/codex-daemon-%d", os.Getuid())); os.IsNotExist(err) {
		t.Skip("requires existing native daemon directory as a mount point")
	}
	for _, mode := range []core.Mode{core.ModeAuto, core.ModeSkip} {
		t.Run(string(mode), func(t *testing.T) {
			home := t.TempDir()
			require.NoError(t, os.Chmod(home, 0700))
			_, _, native := npmFixture(t, home)
			require.NoError(t, exec.Command("cp", bin, native).Run())
			gate := &managedTrial{native: native, lease: t.TempDir(), gateInspection: gateInspection{account: fixtureWorkerAccount, socket: filepath.Join(fixtureSocketDir(t), "rpc.sock")}}
			m := &modeTrial{mode: mode, assigned: true, home: home, managedSocket: gate.socket, managedLease: gate.lease, managed: gate.launch, verify: gate.verify}
			if mode == core.ModeAuto {
				m.stopServer = gate.stopServer
			}
			runConfiguredCLI(t, "shell", nil, m)
			require.Eventually(t, func() bool { return gate.tryLease(t) == nil }, 5*time.Second, 50*time.Millisecond)
			// The driver killed the pane. No process in its pinned chain
			// should still be running when the workspace is collected.
			for _, proc := range gate.owner.bound {
				require.Positive(t, proc.pid)
				require.Eventually(t, func() bool {
					_, err := os.Stat(fmt.Sprintf("/proc/%d/exe", proc.pid))
					return errors.Is(err, os.ErrNotExist)
				}, 5*time.Second, 50*time.Millisecond, "worker process %d", proc.pid)
			}
			_, err := os.Lstat("/etc/codex")
			require.ErrorIs(t, err, os.ErrNotExist)
		})
	}
}

// Inspect the same private server the tmux client connects to. A prompt
// alone is insufficient and SessionStart can run after initial delivery.
type managedTrial struct {
	native string
	lease  string
	owner  *writerPeer
	gateInspection
}

func (m *managedTrial) verify(t *testing.T, p core.Profile, completed bool) bool {
	t.Helper()
	first := m.bound == nil
	path, err := (Reader{}).LocateTranscript(p.Transcript.Path)
	if completed {
		require.NoError(t, err)
		require.NotEmpty(t, path)
		stale := m.gateInspection
		require.False(t, stale.verify(t.Context(), p.Workdir), "fresh worker check must reject existing history")
		stale.rollout = filepath.Join("/other", filepath.Base(path))
		require.False(t, stale.verify(t.Context(), p.Workdir), "same thread in a different directory")
		m.rollout = path
	} else if m.rollout != "" {
		if err != nil || path != m.rollout {
			return false
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return false
	}
	if !m.gateInspection.verify(t.Context(), p.Workdir) {
		return false
	}
	require.ErrorIs(t, m.tryLease(t), unix.EWOULDBLOCK)
	require.False(t, m.owner.lease.heldBy(m.owner.bound[1].pid))
	if completed {
		// Reconnect with the original launch evidence but no cached process IDs.
		fresh := *m.owner
		fresh.bound = [3]processID{}
		check := m.gateInspection
		check.checkPeer = fresh.accepts
		require.True(t, check.verify(t.Context(), p.Workdir))
		require.Equal(t, m.owner.bound, fresh.bound)
	}
	if first {
		// Keep the genuine socket and policy. Each bad identity must
		// independently prevent the same inspection from succeeding.
		other := m.gateInspection
		other.account.user = "other-owner"
		require.False(t, other.verify(t.Context(), p.Workdir))
		other = m.gateInspection
		other.account.workspace = "other-workspace"
		require.False(t, other.verify(t.Context(), p.Workdir))
		other = m.gateInspection
		other.config.url += "/other"
		require.False(t, other.verify(t.Context(), p.Workdir))
		other = m.gateInspection
		other.config.server = "other"
		require.False(t, other.verify(t.Context(), p.Workdir))
		other = m.gateInspection
		other.config.binary = "/different/codex"
		require.False(t, other.verify(t.Context(), p.Workdir))
		wrong := *m.owner
		wrong.lease.path = t.TempDir()
		wrong.lease.dir, err = os.Stat(wrong.lease.path)
		require.NoError(t, err)
		otherLock := acquireFixtureLease(t, wrong.lease.path)
		check := m.gateInspection
		check.checkPeer = wrong.accepts
		require.False(t, check.verify(t.Context(), p.Workdir))
		require.NoError(t, otherLock.Close())
		wrong = *m.owner
		wrong.native = wrong.pao
		require.False(t, check.verify(t.Context(), p.Workdir))
		wrong = *m.owner
		wrong.bound[0].start++
		require.False(t, check.verify(t.Context(), p.Workdir))
		wrong = *m.owner
		wrong.pidFile = filepath.Join(t.TempDir(), "other.pid")
		require.NoError(t, os.WriteFile(wrong.pidFile, []byte(fmt.Sprint(os.Getpid())), 0600))
		require.False(t, check.verify(t.Context(), p.Workdir))
		require.True(t, m.gateInspection.verify(t.Context(), p.Workdir))
	}
	return true
}

func (m *managedTrial) launch(t *testing.T, p core.Profile, l backend.Launch, pao string, spec *confine.Spec, cmd string) string {
	t.Helper()
	const system = "/etc/codex"
	_, err := os.Lstat(system)
	require.ErrorIs(t, err, os.ErrNotExist)
	dir := t.TempDir()
	m.config = workerConfig{server: l.MCPServer, url: l.MCPURL, binary: m.native}
	m.gate, err = launchGate(p, l)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "requirements.toml"), m.gate.policy(), 0600))
	shared := fmt.Sprintf("/tmp/codex-daemon-%d", os.Getuid())
	fi, err := os.Lstat(shared)
	require.NoError(t, err)
	require.True(t, fi.IsDir())
	spec.Places = append(spec.Places, confine.Place{From: filepath.Dir(m.socket), At: shared, Write: true})
	spec.PidFile = filepath.Join(t.TempDir(), "ns.pid")
	owner := &writerPeer{workerPeer: workerPeer{pidFile: spec.PidFile}}
	owner.lease.path = m.lease
	owner.lease.dir, err = os.Lstat(m.lease)
	require.NoError(t, err)
	owner.native, err = os.Stat(m.native)
	require.NoError(t, err)
	owner.pao, err = os.Stat(pao)
	require.NoError(t, err)
	m.owner = owner
	m.checkPeer = owner.accepts
	spec.Policy = &confine.Place{From: dir, At: system}

	spec.ReadOnly = append(spec.ReadOnly, m.lease)
	return confine.PaneCommand(pao, *spec, cmd)
}

// Stop only this fixture's pinned server. A surviving terminal must
// not be enough to authorize another paste.
func (m *managedTrial) stopServer(t *testing.T, p core.Profile) {
	t.Helper()
	pid := m.owner.bound[0].pid
	require.Positive(t, pid)
	proc, err := os.FindProcess(pid)
	require.NoError(t, err)
	defer func() { _ = proc.Release() }()
	require.True(t, m.verify(t, p, false), "same rollout and live server before exit")
	require.NoError(t, proc.Kill())
	require.Eventually(t, func() bool {
		_, err := os.Stat(fmt.Sprintf("/proc/%d/exe", pid))
		return errors.Is(err, os.ErrNotExist)
	}, 5*time.Second, 50*time.Millisecond)
}

func (m *managedTrial) tryLease(t *testing.T) error {
	t.Helper()
	dir, err := os.Open(m.lease)
	require.NoError(t, err)
	defer func() { _ = dir.Close() }()
	return unix.Flock(int(dir.Fd()), unix.LOCK_EX|unix.LOCK_NB)
}
