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
	require.False(t, table.Ready(p, l))
	rw, ro := table.HomeBinds(p, l.Home)
	require.Equal(t, []string{home, filepath.Join(l.Home, ".codex")}, rw, "its own home and the shared login it signs in with")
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
	mountPolicy(t, p, &l)
	require.True(t, table.Ready(p, l))
	require.Equal(t, home, launch())
	require.True(t, table.Ready(p, l))
	l.Hook = "changed"
	require.Equal(t, home, launch())
	require.False(t, table.Ready(p, l), "the new command needs its own policy mounted")
}

func TestReadinessRequiresUnambiguousRollout(t *testing.T) {
	p, l := fixture(t, t.TempDir())
	a := Adapter{}
	_, err := a.Command(p, l)
	require.NoError(t, err)
	home := filepath.Join(p.Transcript.Path, "live")
	mountPolicy(t, p, &l)
	require.True(t, a.Ready(p, l), "a new conversation has no sessions directory")
	dir := filepath.Join(home, "sessions")
	require.NoError(t, os.Mkdir(dir, 0700))
	require.True(t, a.Ready(p, l))
	first := filepath.Join(dir, "rollout-"+firstThread+".jsonl")
	child := filepath.Join(dir, "rollout-"+childThread+".jsonl")
	require.NoError(t, os.WriteFile(child, []byte(rolloutMeta(childThread, p.Workdir, `{"subagent":{"thread_spawn":{}}}`)), 0600))
	require.False(t, a.Ready(p, l), "a child alone cannot receive the next message")
	for _, header := range []string{"", "{", "{}\n", rolloutMeta(firstThread, "/other", `"cli"`), rolloutMeta(secondThread, p.Workdir, `"cli"`)} {
		require.NoError(t, os.WriteFile(first, []byte(header), 0600))
		require.False(t, a.Ready(p, l), header)
	}
	require.NoError(t, os.WriteFile(first, []byte(rolloutMeta(firstThread, p.Workdir, `"cli"`)), 0600))
	require.True(t, a.Ready(p, l), "a native child beside one primary is fine")
	second := filepath.Join(dir, "rollout-"+secondThread+".jsonl")
	require.NoError(t, os.WriteFile(second, nil, 0600))
	require.False(t, a.Ready(p, l), "an incomplete header might be a second primary")
	require.NoError(t, os.Remove(second))
	require.NoError(t, os.Symlink(first, second))
	require.False(t, a.Ready(p, l))
}

func TestFollowWaitsForAnUnambiguousRollout(t *testing.T) {
	p, l := fixture(t, t.TempDir())
	a := Adapter{}
	start, err := a.Command(p, l)
	require.NoError(t, err)
	dir := filepath.Join(strings.TrimPrefix(start.Env[0], "CODEX_HOME="), "sessions", "2026", "12", "21")
	require.NoError(t, os.MkdirAll(dir, 0700))
	first := filepath.Join(dir, "rollout-"+firstThread+".jsonl")
	second := filepath.Join(dir, "rollout-"+secondThread+".jsonl")
	line := func(text string) []byte {
		return []byte(`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","content":[{"text":"` + text + `"}]}}}` + "\n")
	}
	initial := append([]byte(rolloutMeta(firstThread, p.Workdir, `"cli"`)), line("first")...)
	child := filepath.Join(dir, "rollout-"+childThread+".jsonl")
	source := `{"subagent":{"thread_spawn":{"parent_thread_id":"` + firstThread + `","depth":1}}}`
	childData := append([]byte(rolloutMeta(childThread, p.Workdir, source)), line("child")...)
	require.NoError(t, os.WriteFile(child, childData, 0600))
	_, err = (Reader{}).LocateTranscript(p.Transcript.Path)
	require.ErrorIs(t, err, os.ErrNotExist)
	require.NoError(t, os.WriteFile(first, initial, 0600))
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
	require.NoError(t, os.WriteFile(second, append([]byte(rolloutMeta(secondThread, p.Workdir, `"cli"`)), line("wrong session")...), 0600))
	select {
	case err := <-problems:
		require.ErrorContains(t, err, "ambiguous")
	case <-ctx.Done():
		t.Fatal("locator error was not reported")
	}
	require.NoError(t, os.WriteFile(first, append(initial, line("second")...), 0600))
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

func TestSubscriptionLogin(t *testing.T) {
	p, l := fixture(t, t.TempDir())
	a := Adapter{}
	table := backend.Table{Name: a}
	require.ElementsMatch(t, []string{"chatgpt.com", "auth.openai.com"}, table.Pass(p))
	dir := filepath.Join(p.Transcript.Path, "live")
	for range 2 {
		s, err := table.Command(p, l)
		require.NoError(t, err)
		require.Equal(t, []string{"CODEX_HOME=" + dir}, s.Env)
		_, launch, ok := strings.Cut(s.Command, "\nexec ")
		require.True(t, ok)
		require.Contains(t, launch, "--model gpt-5.4")
		require.Contains(t, launch, "-c model_provider=openai -c cli_auth_credentials_store=file")
		config, err := os.ReadFile(filepath.Join(dir, "config.toml"))
		require.NoError(t, err)
		require.Contains(t, string(config), `forced_login_method = "chatgpt"`)
		require.NotContains(t, string(config), "env_key")
		require.NotContains(t, string(config)+s.Command, "synthetic-login")
	}
	require.False(t, a.Ready(p, l))
	mountPolicy(t, p, &l)
	require.True(t, a.Ready(p, l))
}

func TestSubscriptionRequiresNativeLoginBeforeLaunch(t *testing.T) {
	p, l := fixture(t, t.TempDir())
	p.Startup.Command = "codex -c forced_login_method=chatgpt"
	s, err := (Adapter{}).Command(p, l)
	require.NoError(t, err)
	bin := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(bin, "codex"), []byte(`#!/bin/sh
[ -z "$OPENAI_API_KEY$CODEX_API_KEY$OPENAI_BASE_URL$CODEX_ACCESS_TOKEN" ] || exit 9
case "$*" in
  *"login status") exit 7 ;;
  *) exit 0 ;;
esac
`), 0700))
	cmd := exec.Command("sh", "-c", s.Command)
	cmd.Env = append(s.Env, "PATH="+bin+":"+os.Getenv("PATH"), "OPENAI_API_KEY=fallback", "CODEX_API_KEY=fallback", "OPENAI_BASE_URL=other", "CODEX_ACCESS_TOKEN=other", "PAO_AGENT_TOKEN=agent", "PAO_MCP_URL=http://localhost")
	var exit *exec.ExitError
	require.ErrorAs(t, cmd.Run(), &exit)
	require.Equal(t, 7, exit.ExitCode(), "a failed native login check must stop the launch")
	a := Adapter{}
	require.ErrorContains(t, a.LaunchError(p, exit), "login --device-auth")
	_, err = a.Command(p, l)
	require.NoError(t, err)
	require.Same(t, exit, a.LaunchError(p, exit), "a retry must clear the previous login failure")
}

func TestWorkspaceBinding(t *testing.T) {
	p, l := fixture(t, t.TempDir())
	a := Adapter{}
	q := p
	q.WorkspaceID = ""
	require.Error(t, a.CheckProfile(q), "a named account needs its workspace")
	q.WorkspaceID = "malformed; exit 0"
	_, err := a.Command(q, l)
	require.Error(t, err)
	option := "-c forced_chatgpt_workspace_id=" + p.WorkspaceID
	s, err := a.Command(p, l)
	require.NoError(t, err)
	require.Empty(t, a.LoginIssue(p))
	prepare, launch, ok := strings.Cut(s.Command, "\nexec ")
	require.True(t, ok)
	require.Contains(t, prepare, option)
	require.Contains(t, launch, option)
	mountPolicy(t, p, &l)
	require.True(t, a.Ready(p, l))
	for name, change := range map[string]func(*core.Profile){
		"user":      func(q *core.Profile) { q.User, q.LoginOwner = "other", "other" },
		"account":   func(q *core.Profile) { q.Account = "other" },
		"workspace": func(q *core.Profile) { q.WorkspaceID = "22222222-2222-4222-8222-222222222222" },
	} {
		q := p
		change(&q)
		require.False(t, a.Ready(q, l), name)
		_, err = a.Command(q, l)
		require.ErrorContains(t, err, "fresh workdir", name)
	}
	_, err = a.Command(p, l)
	require.NoError(t, err)
	require.True(t, a.Ready(p, l))
}

func TestWorkspaceBoundaryBeforeBinding(t *testing.T) {
	a := Adapter{}
	table := backend.Table{Name: a}
	for _, suffix := range []string{editOption, editOption + shellOption, readShellOption} {
		for _, login := range []string{chatLogin} {
			t.Run(login+suffix, func(t *testing.T) {
				home := t.TempDir()
				p, l := fixture(t, home)
				p.Startup.Command = "codex" + login + suffix
				private := filepath.Join(home, ".pao.codex")
				child := filepath.Join(private, "other")
				require.NoError(t, os.MkdirAll(child, 0700))
				alias := filepath.Join(t.TempDir(), "alias")
				require.NoError(t, os.Symlink(child, alias))
				for _, wd := range []string{"/", filepath.Dir(home), home, private, child, alias} {
					p.Workdir = wd
					p.Transcript.Path = a.TranscriptDir(home, core.Profile{Workdir: wd})
					refused := "dedicated|overlaps the service login directory"
					require.Regexp(t, refused, table.BindTranscript(p), wd)
					_, err := table.Command(p, l)
					require.Regexp(t, refused, err, wd)
					require.NoDirExists(t, p.Transcript.Path)
				}
				// A similarly named sibling is separate from the private tree.
				p.Workdir = private + "-project"
				p.Transcript.Path = a.TranscriptDir(home, p)
				require.NoError(t, table.Check(p), "draft before creating the workdir")
				require.ErrorIs(t, table.BindTranscript(p), os.ErrNotExist)
				require.NoDirExists(t, p.Transcript.Path)
				require.NoError(t, os.Mkdir(p.Workdir, 0700))
				require.NoError(t, table.BindTranscript(p))
			})
		}
	}
}

func TestAdoptionRechecksWorkspaceBoundary(t *testing.T) {
	a := Adapter{}
	table := backend.Table{Name: a}
	p, l := fixture(t, t.TempDir())
	p.Startup.Command += editOption
	_, err := table.Command(p, l)
	require.NoError(t, err)
	home := filepath.Join(p.Transcript.Path, "live")
	mountPolicy(t, p, &l)
	require.True(t, table.Ready(p, l))
	require.NoError(t, os.Rename(p.Workdir, filepath.Join(t.TempDir(), "original")))
	require.NoError(t, os.Symlink(home, p.Workdir))
	require.False(t, table.Ready(p, l))
	require.ErrorContains(t, table.BindTranscript(p), "dedicated")
}

func TestReadinessRequiresCurrentHook(t *testing.T) {
	for _, change := range []string{"missing", "replaced", "link", "command", "timeout", "config-link", "hardlink"} {
		t.Run(change, func(t *testing.T) {
			p, l := fixture(t, t.TempDir())
			table := backend.Table{Name: Adapter{}}
			_, err := table.Command(p, l)
			require.NoError(t, err)
			home := filepath.Join(p.Transcript.Path, "live")
			hook := filepath.Join(home, "hooks.json")
			cfg := filepath.Join(home, "config.toml")
			mountPolicy(t, p, &l)
			require.True(t, table.Ready(p, l))
			switch change {
			case "missing":
				require.NoError(t, os.Remove(hook))
			case "replaced":
				require.NoError(t, os.WriteFile(hook, []byte(`{"hooks":{}}`), 0600))
			case "hardlink":
				require.NoError(t, os.Link(hook, hook+".alias"))
			case "link", "config-link":
				path := hook
				if change == "config-link" {
					path = cfg
				}
				require.NoError(t, os.Rename(path, path+".old"))
				require.NoError(t, os.Symlink(path+".old", path))
			case "command":
				l.Hook = "changed"
			case "timeout":
				l.HookTimeout += time.Second
			}
			require.False(t, table.Ready(p, l))
			_, err = table.Command(p, l)
			require.NoError(t, err)
			// A relaunch writes the gate afresh; only a changed gate needs its
			// own policy mounted before the session is ready again.
			changed := change == "command" || change == "timeout"
			require.Equal(t, !changed, table.Ready(p, l), "the mounted policy, not earlier review, decides")
		})
	}
}

func TestWorkspaceClaimBindsUser(t *testing.T) {
	p, l := fixture(t, t.TempDir())
	a := Adapter{}
	require.NoError(t, a.BindTranscript(p))
	_, err := a.Command(p, l)
	require.NoError(t, err)
	sessions := filepath.Join(p.Transcript.Path, "live", "sessions")
	require.NoError(t, os.MkdirAll(sessions, 0700))
	history := filepath.Join(sessions, "rollout-private.jsonl")
	require.NoError(t, os.WriteFile(history, []byte("fixture history"), 0600))

	other := p
	other.User, other.LoginOwner = "bob", "bob"
	require.ErrorContains(t, a.CheckProfile(other), "fresh workdir")
	require.ErrorContains(t, a.BindTranscript(other), "fresh workdir")
	_, err = a.Command(other, l)
	require.ErrorContains(t, err, "fresh workdir")
	data, err := os.ReadFile(history)
	require.NoError(t, err)
	require.Equal(t, "fixture history", string(data))
	require.NoError(t, a.BindTranscript(p))
}

func TestWorkspaceClaimLegacyAndLinks(t *testing.T) {
	p, _ := fixture(t, t.TempDir())
	a := Adapter{}
	require.NoError(t, os.MkdirAll(p.Transcript.Path, 0700))
	path := filepath.Join(p.Transcript.Path, "owner")
	require.NoError(t, os.WriteFile(path, []byte(p.Name), 0600))
	require.ErrorContains(t, a.BindTranscript(p), "fresh workdir", "a claim without a user belongs to no agent")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, p.Name, string(data), "a legacy claim must not be silently reassigned")
	require.NoError(t, os.Remove(path))
	require.NoError(t, a.BindTranscript(p))
	other := p
	other.Name = "other"
	require.ErrorContains(t, a.BindTranscript(other), "fresh workdir")
	require.NoError(t, os.Link(path, path+".alias"))
	require.Error(t, a.CheckProfile(p))
	require.Error(t, a.BindTranscript(p))
	require.NoError(t, os.Remove(path))
	require.NoError(t, os.Symlink(path+".alias", path))
	require.Error(t, a.CheckProfile(p))
	require.Error(t, a.BindTranscript(p))
}
