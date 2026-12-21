package codex

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/compact"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mirror"
)

func TestHookFailureAndChangedTrust(t *testing.T) {
	a := Adapter{}
	p, l := fixture(t, t.TempDir())
	table := backend.Table{Name: a}
	launch := func() string {
		s, err := table.Command(p, l)
		require.NoError(t, err)
		return strings.TrimPrefix(s.Env[0], "CODEX_HOME=")
	}
	home := launch()
	require.False(t, table.Ready(p))
	rw, ro := table.HomeBinds(p, l.Home)
	require.Equal(t, []string{home}, rw)
	require.Equal(t, []string{filepath.Join(home, "hooks.json")}, ro)
	b, err := os.ReadFile(ro[0])
	require.NoError(t, err)
	var h struct {
		Hooks struct {
			PreToolUse []struct{ Hooks []struct{ Command string } }
		}
	}
	require.NoError(t, json.Unmarshal(b, &h))
	require.Len(t, h.Hooks.PreToolUse, 1)
	cmds := h.Hooks.PreToolUse[0].Hooks
	require.Len(t, cmds, 1)
	require.Equal(t, "false || exit 2", cmds[0].Command)
	var exit *exec.ExitError
	require.ErrorAs(t, exec.Command("sh", "-c", cmds[0].Command).Run(), &exit)
	require.Equal(t, 2, exit.ExitCode())
	// A synthetic entry tests state handling, never passed to a CLI.
	state := "[hooks.state.\"" + ro[0] + ":pre_tool_use:0:0\"]\ntrusted_hash = \"sha256:" + strings.Repeat("a", 64) + "\"\n"
	require.NoError(t, os.WriteFile(filepath.Join(home, "config.toml"), []byte(state), 0600))
	require.True(t, table.Ready(p))
	require.Equal(t, home, launch())
	require.True(t, table.Ready(p))
	l.Hook = "changed"
	require.Equal(t, home, launch())
	require.False(t, table.Ready(p), "the new command must be reviewed")
}

func TestFollowWaitsForAnUnambiguousRollout(t *testing.T) {
	p, l := fixture(t, t.TempDir())
	a := Adapter{}
	start, err := a.Command(p, l)
	require.NoError(t, err)
	dir := filepath.Join(strings.TrimPrefix(start.Env[0], "CODEX_HOME="), "sessions", "2026", "12", "21")
	require.NoError(t, os.MkdirAll(dir, 0700))
	first := filepath.Join(dir, "rollout-one.jsonl")
	second := filepath.Join(dir, "rollout-two.jsonl")
	line := func(text string) []byte {
		return []byte(`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","content":[{"text":"` + text + `"}]}}}` + "\n")
	}
	require.NoError(t, os.WriteFile(first, line("first"), 0600))
	output := make(chan string, 8)
	problems := make(chan error, 8)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	m := mirror.Mirror{Reader: compact.Tap(Reader{}, Reader{}, func(core.ContextReading) {}), Poll: 5 * time.Millisecond, OnError: func(err error) {
		select {
		case problems <- err:
		case <-ctx.Done():
		}
	}}
	done := make(chan error, 1)
	go func() {
		done <- m.Follow(ctx, p.Transcript.Path, mirror.FromStart, func(e core.Entry) {
			select {
			case output <- e.Text:
			case <-ctx.Done():
			}
		})
	}()
	next := func(want string) {
		t.Helper()
		select {
		case got := <-output:
			require.Equal(t, want, got)
		case <-ctx.Done():
			t.Fatal("timed out waiting for " + want)
		}
	}
	next("first")
	require.NoError(t, os.WriteFile(second, line("wrong session"), 0600))
	select {
	case err := <-problems:
		require.ErrorContains(t, err, "ambiguous")
	case <-ctx.Done():
		t.Fatal("locator error was not reported")
	}
	require.NoError(t, os.WriteFile(first, append(line("first"), line("second")...), 0600))
	require.NoError(t, os.Remove(second))
	next("second")
	cancel()
	require.NoError(t, <-done)
}

func TestCheckProfileRejectsPublicTranscriptDirectory(t *testing.T) {
	p, _ := fixture(t, t.TempDir())
	a := Adapter{}
	require.NoError(t, os.MkdirAll(p.Transcript.Path, 0o700))
	require.NoError(t, a.CheckProfile(p))
	require.NoError(t, os.Chmod(p.Transcript.Path, 0o755))
	require.ErrorContains(t, a.CheckProfile(p), "expected a private directory")
}
