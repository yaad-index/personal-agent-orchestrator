//go:build linux && contract && spike

package codex

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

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
			_, _, native := npmFixture(t, home)
			require.NoError(t, exec.Command("cp", bin, native).Run())
			gate := &managedTrial{native: native, socket: filepath.Join(fixtureSocketDir(t), "rpc.sock")}
			m := &modeTrial{mode: mode, assigned: true, home: home, managed: gate.launch, verify: gate.verify}
			runConfiguredCLI(t, "shell", nil, m)
			_, err := os.Lstat("/etc/codex")
			require.ErrorIs(t, err, os.ErrNotExist)
		})
	}
}

// Inspect the same private server the tmux client connects to. A prompt
// alone is insufficient and SessionStart can run after initial delivery.
type managedTrial struct {
	native, socket, command string
	bound                   os.FileInfo
}

func (m *managedTrial) verify(t *testing.T, p core.Profile) bool {
	t.Helper()
	c, target := inspectFixtureServer(t, m.socket)
	defer func() { _ = c.Close() }()
	info, err := os.Lstat(target)
	require.NoError(t, err)
	require.NotZero(t, info.Mode()&os.ModeSocket)
	if m.bound != nil && !os.SameFile(info, m.bound) {
		return false
	}
	m.bound = info
	hooks := fixtureRPC(t, c, "hooks/list", map[string]any{"cwds": []string{p.Workdir}})
	return matchesManagedGate(hooks, p.Workdir, m.command)
}

func (m *managedTrial) launch(t *testing.T, p core.Profile, pao string, spec *confine.Spec, cmd string) string {
	t.Helper()
	const system = "/etc/codex"
	_, err := os.Lstat(system)
	require.ErrorIs(t, err, os.ErrNotExist)
	dir := t.TempDir()
	// Use the exact gate command produced for this workspace. The
	// managed layer replaces the unreviewed user hook in this trial.
	raw, err := readSetting(filepath.Join(p.Transcript.Path, "live", "hooks.json"))
	require.NoError(t, err)
	var generated struct {
		Hooks struct {
			PreToolUse []struct{ Hooks []struct{ Command string } }
		}
	}
	require.NoError(t, json.Unmarshal(raw, &generated))
	require.Len(t, generated.Hooks.PreToolUse, 1)
	hooks := generated.Hooks.PreToolUse[0].Hooks
	require.Len(t, hooks, 1)
	m.command = hooks[0].Command
	require.NotEmpty(t, m.command)
	policy := fmt.Sprintf(`allow_managed_hooks_only = true
[features]
hooks = true
[[hooks.PreToolUse]]
matcher = ".*"
[[hooks.PreToolUse.hooks]]
type = "command"
command = %q
timeout = 5
`, m.command)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "requirements.toml"), []byte(policy), 0600))
	// Cover the staging directory too. The server sees the policy only
	// through the read-only mount in this disposable namespace.
	spec.Mask = append(spec.Mask, dir)
	shared := fmt.Sprintf("/tmp/codex-daemon-%d", os.Getuid())
	fi, err := os.Lstat(shared)
	require.NoError(t, err)
	require.True(t, fi.IsDir())
	spec.Places = append(spec.Places, confine.Place{From: filepath.Dir(m.socket), At: shared, Write: true})
	spec.Places = append(spec.Places, confine.Place{From: dir, At: system})

	// Keep the adapter's native login preflight and all -c options on
	// the server, including shell_environment_policy.inherit=core.
	prepare, launch, ok := strings.Cut(cmd, "&&\nexec ")
	require.True(t, ok)
	launch, ok = strings.CutSuffix(launch, " --strict-config --no-alt-screen")
	require.True(t, ok)
	launch = strings.Replace(launch, " --model gpt-6.1-sol", " -c model=gpt-6.1-sol", 1)
	launch = strings.Replace(launch, " --ask-for-approval never", " -c approval_policy=never", 1)
	inner := prepare + fmt.Sprintf(`&&
test -r /etc/codex/requirements.toml && test ! -w /etc/codex/requirements.toml || exit 1
test ! -w /etc || exit 1
%[3]s app-server --strict-config --listen unix://%[2]s >/dev/null &
server=$!
while ! test -S %[2]s; do kill -0 "$server" || exit 1; sleep 0.05; done
exec %[1]s --no-alt-screen --remote unix://%[2]s`, backend.ShellQuote(m.native), backend.ShellQuote(m.socket), launch)

	// Stand in for a host with a read-only /etc and an empty policy mount
	// point. Never create it on the machine running this test.
	pane := confine.PaneCommand(pao, *spec, inner)
	return "exec bwrap --die-with-parent --unshare-user --bind / / --dev-bind /dev /dev --tmpfs /etc" +
		" --ro-bind /etc/passwd /etc/passwd --ro-bind /etc/group /etc/group --ro-bind /etc/hosts /etc/hosts" +
		" --dir /etc/codex --remount-ro /etc -- " + strings.TrimPrefix(pane, "exec ")
}
