package tmux

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/testdir"
	"github.com/yaad-index/personal-agent-orchestrator/internal/tmux/tmuxtest"
)

// newDriver returns a Driver on a private tmux server that is torn down with
// the test. The tests run real tmux; without it they cannot say anything.
func newDriver(t *testing.T) *Driver {
	t.Helper()
	tmuxtest.Need(t)
	sock := fmt.Sprintf("pao-test-%d", time.Now().UnixNano())
	d := New(WithSocket(sock), WithPasteSettle(50*time.Millisecond))
	t.Cleanup(func() { _, _ = d.run(context.Background(), nil, "kill-server") })
	return d
}

func waitFor(t *testing.T, d *Driver, agent, want string) string {
	t.Helper()
	var pane string
	require.Eventually(t, func() bool {
		var err error
		pane, err = d.Capture(context.Background(), agent)
		return err == nil && strings.Contains(pane, want)
	}, 5*time.Second, 50*time.Millisecond, "pane never contained %q", want)
	return pane
}

func TestSessionLifecycle(t *testing.T) {
	d := newDriver(t)
	ctx := context.Background()

	ok, err := d.HasSession(ctx, "a")
	require.NoError(t, err)
	assert.False(t, ok, "no server yet means no session, not an error")

	require.NoError(t, d.NewSession(ctx, "a", t.TempDir(), "cat", nil))
	ok, err = d.HasSession(ctx, "a")
	require.NoError(t, err)
	assert.True(t, ok)

	assert.Error(t, d.NewSession(ctx, "a", "", "cat", nil), "a second session of the same name is refused")

	require.NoError(t, d.KillSession(ctx, "a"))
	ok, err = d.HasSession(ctx, "a")
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestNewSessionPassesItsEnvironmentToTheCommand(t *testing.T) {
	d := newDriver(t)
	ctx := context.Background()
	require.NoError(t, d.NewSession(ctx, "a", "", `sh -c 'echo "who=$PAO_TEST_WHO sock=$PAO_TEST_SOCK"; exec cat'`,
		[]string{"PAO_TEST_WHO=agent-a", "PAO_TEST_SOCK=/run/x y.sock"}))

	waitFor(t, d, "a", "who=agent-a sock=/run/x y.sock")
}

func TestHasSessionMatchesExactly(t *testing.T) {
	d := newDriver(t)
	ctx := context.Background()
	require.NoError(t, d.NewSession(ctx, "alpha", "", "cat", nil))

	ok, err := d.HasSession(ctx, "alp")
	require.NoError(t, err)
	assert.False(t, ok, "a name prefix must not match another agent's session")
}

func TestPasteArrivesVerbatim(t *testing.T) {
	d := newDriver(t)
	ctx := context.Background()
	require.NoError(t, d.NewSession(ctx, "a", "", "cat", nil))

	// Quotes, a dollar sign, a semicolon and a tmux key name must all be
	// typed as text, and the Enter must submit them (cat echoes the line).
	text := `[h]: say "hi" $HOME; Enter C-c`
	require.NoError(t, d.Paste(ctx, "a", text))

	pane := waitFor(t, d, "a", "C-c")
	assert.Equal(t, 2, strings.Count(pane, text), "typed once by the terminal, echoed once by cat after Enter")
}

func TestPasteMultiLine(t *testing.T) {
	d := newDriver(t)
	ctx := context.Background()
	require.NoError(t, d.NewSession(ctx, "a", "", "cat", nil))

	require.NoError(t, d.Paste(ctx, "a", "line one\nline two"))
	pane := waitFor(t, d, "a", "line two")
	assert.Contains(t, pane, "line one")
}

func TestCancelledPasteStillSubmitsSoTheNextOneIsNotGlued(t *testing.T) {
	d := newDriver(t)
	d.settle = 300 * time.Millisecond
	bg := context.Background()
	require.NoError(t, d.NewSession(bg, "a", "", "cat", nil))

	// The first paste's context ends during the settle pause, after the text
	// reached the pane and before the Enter.
	ctx, cancel := context.WithTimeout(bg, 100*time.Millisecond)
	defer cancel()
	require.NoError(t, d.Paste(ctx, "a", "FIRST-line"))
	require.NoError(t, d.Paste(bg, "a", "SECOND-line"))

	for _, want := range []string{"FIRST-line", "SECOND-line"} {
		require.Eventually(t, func() bool {
			pane, err := d.Capture(bg, "a")
			return err == nil && strings.Count(pane, want) == 2
		}, 5*time.Second, 50*time.Millisecond, "%s should be typed once and echoed once", want)
	}
	pane, err := d.Capture(bg, "a")
	require.NoError(t, err)
	assert.NotContains(t, pane, "FIRST-lineSECOND-line", "the two pastes must not be glued into one line")
}

func TestPasteWithAnAlreadyCancelledContextPastesNothing(t *testing.T) {
	d := newDriver(t)
	bg := context.Background()
	require.NoError(t, d.NewSession(bg, "a", "", "cat", nil))

	ctx, cancel := context.WithCancel(bg)
	cancel()
	assert.Error(t, d.Paste(ctx, "a", "NEVER-SENT"))

	time.Sleep(200 * time.Millisecond)
	pane, err := d.Capture(bg, "a")
	require.NoError(t, err)
	assert.NotContains(t, pane, "NEVER-SENT")
}

func TestConcurrentPastesToOneAgentDoNotInterleave(t *testing.T) {
	d := newDriver(t)
	ctx := context.Background()
	require.NoError(t, d.NewSession(ctx, "a", "", "cat", nil))

	const n = 8
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			assert.NoError(t, d.Paste(ctx, "a", fmt.Sprintf("<<msg-%d-%s>>", i, strings.Repeat("x", 40))))
		}()
	}
	wg.Wait()

	// Each message is typed once and echoed once by cat, whole.
	for i := range n {
		want := fmt.Sprintf("<<msg-%d-%s>>", i, strings.Repeat("x", 40))
		require.Eventually(t, func() bool {
			pane, err := d.Capture(ctx, "a")
			return err == nil && strings.Count(pane, want) == 2
		}, 5*time.Second, 50*time.Millisecond, "message %d did not arrive whole", i)
	}
}

func TestOperationsOnMissingSession(t *testing.T) {
	d := newDriver(t)
	ctx := context.Background()
	require.NoError(t, d.NewSession(ctx, "a", "", "cat", nil))

	_, err := d.Capture(ctx, "ghost")
	assert.Error(t, err)
	assert.Error(t, d.Paste(ctx, "ghost", "x"))
	assert.Error(t, d.KillSession(ctx, "ghost"))
}

func TestSessionsListsTheAgentsWithASession(t *testing.T) {
	d := newDriver(t)
	ctx := context.Background()
	got, err := d.Sessions(ctx)
	require.NoError(t, err, "no server is no sessions")
	assert.Empty(t, got)

	require.NoError(t, d.NewSession(ctx, "a", "", "sleep 30", nil))
	require.NoError(t, d.NewSession(ctx, "b-2", "", "sleep 30", nil))
	out, err := exec.Command("tmux", "-L", d.socket, "new-session", "-d", "-s", "not-pao", "sleep 30").CombinedOutput()
	require.NoError(t, err, string(out))

	got, err = d.Sessions(ctx)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"a", "b-2"}, got, "only pao's sessions, by agent name")
}

func TestAServerThatIsGoneOrGoingHoldsNoSession(t *testing.T) {
	for _, stderr := range []string{
		"can't find session: pao-a",
		"no server running on /tmp/tmux-1000/x",
		"error connecting to /tmp/tmux-1000/x (No such file or directory)",
		"server exited unexpectedly",
	} {
		assert.True(t, isNoSession(&runError{stderr: stderr, err: errors.New("exit status 1")}), stderr)
	}
	assert.False(t, isNoSession(&runError{stderr: "unknown option -- z", err: errors.New("exit status 1")}))
	assert.False(t, isNoSession(errors.New("exit status 1")))
}

func TestSessionLabel(t *testing.T) {
	d, ctx := newDriver(t), t.Context()
	for _, name := range []string{"a-long", "a"} {
		require.NoError(t, d.NewSession(ctx, name, "", "sleep 60", []string{"PAO_SESSION_LABEL=" + name}))
	}
	require.NoError(t, d.NewSession(ctx, "old", "", "sleep 60", nil))
	for _, name := range []string{"a", "a-long", "old"} {
		label, err := d.SessionLabel(ctx, name)
		require.NoError(t, err)
		if name == "old" {
			assert.Empty(t, label)
		} else {
			assert.Equal(t, name, label)
		}
	}
}

func TestAgentPaneSurvivesFocusAndDriverChanges(t *testing.T) {
	d, ctx := newDriver(t), t.Context()
	require.NoError(t, d.NewSession(ctx, "a", "", "cat", []string{"PAO_SESSION_LABEL=original"}))
	original, err := d.agentPane(ctx, "a")
	require.NoError(t, err)
	split, err := d.run(ctx, nil, "split-window", "-t", original.target, "-P", "-F", "#{pane_id}", "cat")
	require.NoError(t, err)
	// A restarted driver must recover the same pane without process memory.
	restarted := New(WithSocket(d.socket))
	require.NoError(t, restarted.SendKeys(ctx, "a", "KEYS", "Enter"))
	waitFor(t, restarted, "a", "KEYS")
	window, err := d.run(ctx, nil, "new-window", "-t", exact("a")+":", "-P", "-F", "#{pane_id}", "cat")
	require.NoError(t, err)
	label, err := restarted.SessionLabel(ctx, "a")
	require.NoError(t, err)
	require.Equal(t, "original", label)
	require.NoError(t, restarted.Paste(ctx, "a", "MESSAGE"))
	waitFor(t, restarted, "a", "MESSAGE")
	for _, other := range [][]byte{split, window} {
		out, err := d.run(ctx, nil, "capture-pane", "-p", "-t", strings.TrimSpace(string(other)))
		require.NoError(t, err)
		require.Empty(t, strings.TrimSpace(string(out)))
	}
	_, err = d.run(ctx, nil, "kill-pane", "-t", original.target)
	require.NoError(t, err)
	require.True(t, restarted.AgentGone(ctx, "a"))
	require.Error(t, restarted.Paste(ctx, "a", "wrong"))
	require.Error(t, restarted.SendKeys(ctx, "a", "Enter"))
	_, err = restarted.Capture(ctx, "a")
	require.Error(t, err)
	_, err = restarted.SessionLabel(ctx, "a")
	require.Error(t, err)
}

func TestEnterFollowsPasteAcrossFocusChange(t *testing.T) {
	d, ctx := newDriver(t), t.Context()
	d.settle = time.Second
	require.NoError(t, d.NewSession(ctx, "a", "", "cat", nil))
	done := make(chan error, 1)
	go func() { done <- d.Paste(ctx, "a", "one-line") }()
	waitFor(t, d, "a", "one-line")
	_, err := d.run(ctx, nil, "split-window", "-t", exact("a")+":", "cat")
	require.NoError(t, err)
	select {
	case <-done:
		t.Fatal("focus must change during the settle pause")
	default:
	}
	require.NoError(t, <-done)
	require.Eventually(t, func() bool {
		text, err := d.Capture(ctx, "a")
		return err == nil && strings.Count(text, "one-line") == 2
	}, time.Second, 20*time.Millisecond)
}

func TestRespawnCannotReplaceAgent(t *testing.T) {
	d, ctx := newDriver(t), t.Context()
	require.NoError(t, d.NewSession(ctx, "a", "", "cat", nil))
	p, err := d.agentPane(ctx, "a")
	require.NoError(t, err)
	_, err = d.run(ctx, nil, "respawn-pane", "-k", "-t", p.target, "cat")
	require.NoError(t, err)
	require.True(t, d.AgentGone(ctx, "a"))
	require.Error(t, d.Paste(ctx, "a", "wrong"))
	_, err = d.SessionLabel(ctx, "a")
	require.Error(t, err)
}

func TestLegacySessionRequiresSinglePane(t *testing.T) {
	d, ctx := newDriver(t), t.Context()
	_, err := d.run(ctx, nil, "new-session", "-d", "-s", SessionName("old"), "cat")
	require.NoError(t, err)
	require.NoError(t, d.Paste(ctx, "old", "legacy"))
	waitFor(t, d, "old", "legacy")
	_, err = d.run(ctx, nil, "new-window", "-t", exact("old")+":", "cat")
	require.NoError(t, err)
	require.False(t, d.AgentGone(ctx, "old"))
	require.Error(t, d.Paste(ctx, "old", "ambiguous"))
	_, err = d.SessionLabel(ctx, "old")
	require.Error(t, err)
}

func TestRespawnDuringPasteStopsSubmission(t *testing.T) {
	d, ctx := newDriver(t), t.Context()
	d.settle = time.Second
	require.NoError(t, d.NewSession(ctx, "a", "", "cat", nil))
	p, err := d.agentPane(ctx, "a")
	require.NoError(t, err)
	done := make(chan error, 1)
	go func() { done <- d.Paste(ctx, "a", "unsubmitted") }()
	waitFor(t, d, "a", "unsubmitted")
	_, err = d.run(ctx, nil, "respawn-pane", "-k", "-t", p.target, "cat")
	require.NoError(t, err)
	require.Error(t, <-done)
}

// paneEnviron is the environment of the process in agent's pane.
func paneEnviron(t *testing.T, d *Driver, agent string) string {
	t.Helper()
	out, err := d.run(context.Background(), nil, "display-message", "-p", "-t", exact(agent)+":", "#{pane_pid}")
	require.NoError(t, err)
	// The pane's command runs at the end of a chain of shells: read the
	// environment of the sleep it starts, once it is there.
	var env string
	require.Eventually(t, func() bool {
		pid, ok := descendant(strings.TrimSpace(string(out)), "sleep")
		if !ok {
			return false
		}
		b, err := os.ReadFile("/proc/" + pid + "/environ")
		env = strings.ReplaceAll(string(b), "\x00", "\n")
		return err == nil && env != ""
	}, 5*time.Second, 10*time.Millisecond, "the pane's command is running")
	return env
}

// TestAServerStartedWithAnEnvironmentHoldsOnlyThat pins WithEnv: a session
// started on the server it starts inherits the environment it was given and
// its own variables, and nothing of the process that runs tmux.
func TestAServerStartedWithAnEnvironmentHoldsOnlyThat(t *testing.T) {
	t.Setenv("PAO_TEST_LEAK", "from-the-parent")
	d := newDriver(t)
	d.env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "PAO_TEST_KEPT=kept"}
	require.NoError(t, d.NewSession(context.Background(), "a", "", "sleep 30", []string{"PAO_TEST_OWN=own"}))
	env := paneEnviron(t, d, "a")
	assert.Contains(t, env, "PAO_TEST_KEPT=kept\n")
	assert.Contains(t, env, "PAO_TEST_OWN=own\n", "the session's own variables still reach it")
	assert.NotContains(t, env, "PAO_TEST_LEAK", "nothing of the parent's environment")
}

// TestADriverGivenAnEnvironmentKeepsPaosTmuxDirectory pins that a driver
// given a whole environment still finds its server where pao's TMUX_TMPDIR
// says, as a driver given none does, and that the variable reaches no pane
// it was not given to.
func TestADriverGivenAnEnvironmentKeepsPaosTmuxDirectory(t *testing.T) {
	dir := testdir.Short(t)
	t.Setenv("TMUX_TMPDIR", dir)
	d := newDriver(t)
	d.env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir()}
	require.NoError(t, d.NewSession(context.Background(), "a", "", "sleep 30", nil))
	assert.FileExists(t, filepath.Join(dir, fmt.Sprintf("tmux-%d", os.Getuid()), d.socket), "the server is under TMUX_TMPDIR")
	assert.NotContains(t, paneEnviron(t, d, "a"), "TMUX_TMPDIR=")

	plain := New(WithSocket(d.socket))
	ok, err := plain.HasSession(context.Background(), "a")
	require.NoError(t, err)
	assert.True(t, ok, "a driver given no environment reaches the same server")
}

// TestKeepOnlyEnvScrubsAServerStartedBefore pins KeepOnlyEnv with WithEnv,
// as pao uses them: a server started with the whole environment, as one left
// by an earlier pao, gives a later session only what keep names. Some tmux
// versions build a new session from the server's global environment, others
// from the environment of the client that asks, so both are kept to the list.
func TestKeepOnlyEnvScrubsAServerStartedBefore(t *testing.T) {
	t.Setenv("PAO_TEST_LEAK", "from-before")
	d := newDriver(t)
	require.NoError(t, d.NewSession(context.Background(), "old", "", "sleep 30", nil))
	require.Contains(t, paneEnviron(t, d, "old"), "PAO_TEST_LEAK=from-before", "the server holds the whole environment")

	keep := func(name string) bool { return name == "PATH" || name == "HOME" }
	d.env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME")}
	require.NoError(t, d.KeepOnlyEnv(context.Background(), keep))
	out, err := d.run(context.Background(), nil, "show-environment", "-g")
	require.NoError(t, err)
	assert.NotContains(t, string(out), "PAO_TEST_LEAK=", "the server's global environment is scrubbed")
	require.NoError(t, d.NewSession(context.Background(), "new", "", "sleep 30", nil))
	env := paneEnviron(t, d, "new")
	assert.NotContains(t, env, "PAO_TEST_LEAK")
	assert.Contains(t, env, "PATH=")

	other := New(WithSocket(fmt.Sprintf("pao-test-none-%d", time.Now().UnixNano())))
	assert.NoError(t, other.KeepOnlyEnv(context.Background(), func(string) bool { return false }), "no server is nothing to do")
}

// TestANewPaneHoldsOnlyWhatTheDriverKeepsWhateverTheServerHolds pins the
// filter on a new pane's command: on a server that still holds a variable
// the driver was not given, unscrubbed, as a tmux version may pass on the
// server's own environment, a pane started through the driver lacks it and
// keeps what it was given and its session's own variables.
func TestANewPaneHoldsOnlyWhatTheDriverKeepsWhateverTheServerHolds(t *testing.T) {
	t.Setenv("PAO_TEST_LEAK", "server-held")
	d := newDriver(t)
	require.NoError(t, d.NewSession(context.Background(), "old", "", "sleep 30", nil))
	out, err := d.run(context.Background(), nil, "show-environment", "-g", "PAO_TEST_LEAK")
	require.NoError(t, err)
	require.Contains(t, string(out), "server-held", "the server holds it")

	d.env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "LC_TIME=C"}
	require.NoError(t, d.NewSession(context.Background(), "new", "", "sleep 30", []string{"PAO_TEST_OWN=own"}))
	env := paneEnviron(t, d, "new")
	assert.NotContains(t, env, "PAO_TEST_LEAK")
	assert.Contains(t, env, "LC_TIME=C\n")
	assert.Contains(t, env, "PAO_TEST_OWN=own\n")
	assert.Contains(t, env, "TMUX_PANE=", "and what tmux sets for it")
}

// descendant is pid itself or the first process under it named comm.
func descendant(pid, comm string) (string, bool) {
	if b, err := os.ReadFile("/proc/" + pid + "/comm"); err == nil && strings.TrimSpace(string(b)) == comm {
		return pid, true
	}
	b, err := os.ReadFile("/proc/" + pid + "/task/" + pid + "/children")
	if err != nil {
		return "", false
	}
	for _, c := range strings.Fields(string(b)) {
		if p, ok := descendant(c, comm); ok {
			return p, true
		}
	}
	return "", false
}

func TestAgentGoneRequiresConfirmedExit(t *testing.T) {
	d, ctx := newDriver(t), t.Context()
	require.NoError(t, d.NewSession(ctx, "idle", "", "cat", nil))
	require.False(t, d.AgentGone(ctx, "idle"))
	require.True(t, d.AgentGone(ctx, "missing"))
	require.False(t, New(WithBinary("missing-test-terminal")).AgentGone(ctx, "idle"))
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	require.False(t, d.AgentGone(cancelled, "idle"))
	_, err := d.run(ctx, nil, "set-option", "-w", "-t", exact("idle")+":", "remain-on-exit", "on")
	require.NoError(t, err)
	require.NoError(t, d.SendKeys(ctx, "idle", "C-d"))
	require.Eventually(t, func() bool { return d.AgentGone(ctx, "idle") }, 3*time.Second, 20*time.Millisecond)
	exists, err := d.HasSession(ctx, "idle")
	require.NoError(t, err)
	require.True(t, exists)
	require.NoError(t, d.KillSession(ctx, "idle"))
	require.Eventually(t, func() bool { return d.AgentGone(ctx, "idle") }, 3*time.Second, 20*time.Millisecond)
}
