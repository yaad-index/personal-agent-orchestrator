//go:build linux && contract && spike

package codex

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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
			m := &modeTrial{mode: mode, assigned: true, home: home, managed: gate.launch, verify: gate.verify}
			runConfiguredCLI(t, "shell", nil, m)
			require.Eventually(t, func() bool { return gate.tryLease(t) == nil }, 5*time.Second, 50*time.Millisecond)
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

	// Keep the adapter's native login preflight and all -c options on
	// the server, including shell_environment_policy.inherit=core.
	prepare, launch, ok := strings.Cut(cmd, "&&\nexec ")
	require.True(t, ok)
	launch, ok = strings.CutSuffix(launch, " --strict-config --no-alt-screen")
	require.True(t, ok)
	launch = strings.Replace(launch, " --model gpt-6.1-sol", " -c model=gpt-6.1-sol", 1)
	launch = strings.Replace(launch, " --ask-for-approval never", " -c approval_policy=never", 1)
	spec.ReadOnly = append(spec.ReadOnly, m.lease)
	server := prepare + fmt.Sprintf(`&&
test -r /etc/codex/requirements.toml && test ! -w /etc/codex/requirements.toml || exit 1
test ! -w /etc || exit 1
exec %s app-server --strict-config --listen unix://%s`, launch, backend.ShellQuote(m.socket))
	// Keep the TUI out of the lease. Only the server runs login status.
	inner := fmt.Sprintf(`unset OPENAI_API_KEY CODEX_API_KEY OPENAI_BASE_URL CODEX_ACCESS_TOKEN
flock -n -F %[3]s sh -c %[4]s >/dev/null &
server=$!
while ! test -S %[2]s; do kill -0 "$server" || exit 1; sleep 0.05; done
exec %[1]s --no-alt-screen --remote unix://%[2]s`, backend.ShellQuote(m.native), backend.ShellQuote(m.socket), backend.ShellQuote(m.lease), backend.ShellQuote(server))

	return confine.PaneCommand(pao, *spec, inner)
}

func (m *managedTrial) tryLease(t *testing.T) error {
	t.Helper()
	dir, err := os.Open(m.lease)
	require.NoError(t, err)
	defer func() { _ = dir.Close() }()
	return unix.Flock(int(dir.Fd()), unix.LOCK_EX|unix.LOCK_NB)
}
