package codex

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

func TestServiceLogin(t *testing.T) {
	home := t.TempDir()
	a := Adapter{}
	p, l := fixture(t, home)
	p.Startup.Command = "codex" + chatLogin
	p.User, p.LoginOwner, p.Account, p.WorkspaceID = "alice", "alice", "work", "11111111-1111-4111-8111-111111111111"
	dir := filepath.Join(home, ".codex")
	target := filepath.Join(dir, "auth.json")
	require.NoError(t, os.RemoveAll(dir), "no service login yet")
	_, err := a.Command(p, l)
	require.ErrorContains(t, err, "CODEX_HOME="+backend.ShellQuote(dir))
	require.NoError(t, os.Mkdir(dir, 0700))
	require.NoError(t, os.WriteFile(target, []byte("synthetic-login"), 0600))
	var links []string
	for _, name := range []string{"left", "right"} {
		q := p
		q.Name = name
		q.Workdir = t.TempDir()
		q.Transcript.Path = a.TranscriptDir(home, q)
		live := filepath.Join(q.Transcript.Path, "live")
		link := filepath.Join(live, "auth.json")
		links = append(links, link)
		for range 2 {
			start, err := a.Command(q, l)
			require.NoError(t, err)
			require.Equal(t, 1, strings.Count(start.Command, "--no-daemon"))
			require.NotContains(t, start.Command, "synthetic-login")
			require.Equal(t, []string{"CODEX_HOME=" + live}, start.Env)
			require.Empty(t, a.LoginIssue(q))
			rw, _ := a.SessionBinds(q, home)
			require.ElementsMatch(t, []string{live, dir}, rw)
			got, err := os.Readlink(link)
			require.NoError(t, err)
			require.Equal(t, target, got)
		}
		other := q
		other.User = "bob"
		_, err := a.Command(other, l)
		require.ErrorContains(t, err, "login_owner")
		other = q
		other.LoginOwner = ""
		_, err = a.Command(other, l)
		require.ErrorContains(t, err, "login_owner", "an agent has no login of its own")
	}
	require.NotEqual(t, links[0], links[1])
	require.NoError(t, os.WriteFile(target+".new", []byte("rotated"), 0600))
	require.NoError(t, os.Rename(target+".new", target))
	for _, link := range links {
		data, err := os.ReadFile(link)
		require.NoError(t, err)
		require.Equal(t, "rotated", string(data))
	}
	require.NoError(t, os.Remove(target))
	for _, link := range links {
		_, err := os.Stat(link)
		require.ErrorIs(t, err, os.ErrNotExist)
	}
}

func TestServiceLoginRefusesSubstitution(t *testing.T) {
	home := t.TempDir()
	p, l := fixture(t, home)
	p.Startup.Command = "codex" + chatLogin
	p.User, p.LoginOwner, p.Account, p.WorkspaceID = "alice", "alice", "work", "11111111-1111-4111-8111-111111111111"
	dir := filepath.Join(home, ".codex")
	require.NoError(t, os.MkdirAll(dir, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "auth.json"), []byte("fixture"), 0600))
	live := filepath.Join(p.Transcript.Path, "live")
	require.NoError(t, os.MkdirAll(live, 0700))
	link := filepath.Join(live, "auth.json")
	a := Adapter{}
	require.NotEmpty(t, a.LoginIssue(p))
	_, err := os.Lstat(link)
	require.ErrorIs(t, err, os.ErrNotExist)
	require.NoError(t, os.Chmod(dir, 0770))
	_, err = a.Command(p, l)
	require.ErrorContains(t, err, "group or public write")
	require.NoError(t, os.Chmod(dir, 0700))
	require.NoError(t, os.WriteFile(link, []byte("existing"), 0600))
	_, err = a.Command(p, l)
	require.ErrorContains(t, err, "refusing to replace")
	data, err := os.ReadFile(link)
	require.NoError(t, err)
	require.Equal(t, "existing", string(data))
	require.NoError(t, os.Remove(link))
	require.NoError(t, os.Symlink(filepath.Join(home, "other"), link))
	_, err = a.Command(p, l)
	require.ErrorContains(t, err, "refusing to replace")
	p.Workdir = dir
	p.Transcript = core.Transcript{Format: Name, Path: a.TranscriptDir(home, core.Profile{Workdir: dir})}
	_, err = a.Command(p, l)
	require.ErrorContains(t, err, "overlaps")
}

func TestServiceLoginMatchesSessionBinds(t *testing.T) {
	home := t.TempDir()
	p, l := fixture(t, home)
	p.Startup.Command = "codex" + chatLogin
	p.User, p.LoginOwner, p.Account, p.WorkspaceID = "alice", "alice", "work", "11111111-1111-4111-8111-111111111111"
	dir := filepath.Join(home, ".codex")
	require.NoError(t, os.MkdirAll(dir, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "auth.json"), []byte("synthetic"), 0600))
	a := Adapter{}
	_, err := a.Command(p, l)
	require.NoError(t, err)
	for _, tc := range []struct {
		name   string
		change func(*core.Profile)
	}{
		{"eligible", func(*core.Profile) {}},
		{"different user", func(q *core.Profile) { q.User = "bob" }},
		{"no owner", func(q *core.Profile) { q.LoginOwner = "" }},
		{"no account", func(q *core.Profile) { q.Account = "" }},
		{"no workspace", func(q *core.Profile) { q.WorkspaceID = "" }},
		{"API", func(q *core.Profile) { q.Startup.Command = "codex" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := p
			tc.change(&q)
			rw, _ := a.SessionBinds(q, home)
			if tc.name == "eligible" {
				require.Contains(t, rw, dir)
				require.NoError(t, checkProfileLogin(q, false))
			} else {
				require.NotContains(t, rw, dir)
				require.Error(t, checkProfileLogin(q, false))
			}
		})
	}
}

func TestProvisionedLoginLifecycle(t *testing.T) {
	home := t.TempDir()
	a := Adapter{}
	p, l := fixture(t, home)
	p.ProvisionedLogin = true
	p.Startup.Command = "codex" + chatLogin
	p.User, p.LoginOwner, p.Account, p.WorkspaceID = "alice", "alice", "work", "11111111-1111-4111-8111-111111111111"
	dir := filepath.Join(home, ".codex")
	target := filepath.Join(dir, "auth.json")
	require.NoError(t, os.WriteFile(target, []byte("synthetic-login"), 0600))
	p.Transcript.Path = a.TranscriptDir(home, p)
	noMCP := l
	noMCP.MCPURL = ""
	_, err := a.Command(p, noMCP)
	require.Error(t, err)
	for _, option := range []string{"", editOption} {
		p.Startup.Command = "codex" + chatLogin + option
		start, err := a.Command(p, l)
		require.NoError(t, err)
		require.NotNil(t, start.Project)
		require.NotNil(t, start.Project.Policy)
		require.Equal(t, 1, strings.Count(start.Project.Command, "--no-daemon"))
		require.False(t, a.Ready(p, l))
		l.PolicyMounted = func(want backend.SystemPolicy) bool {
			return want.Path == start.Project.Policy.Path && string(want.Data) == string(start.Project.Policy.Data)
		}
		root := filepath.Join(p.Transcript.Path, "live", "sessions")
		require.NoError(t, os.MkdirAll(root, 0700))
		file := filepath.Join(root, "rollout-"+firstThread+".jsonl")
		require.NoError(t, os.WriteFile(file, []byte(rolloutMeta(firstThread, p.Workdir, `"cli"`)), 0600))
		require.True(t, a.Ready(p, l))
		resume := p
		resume.ResumeID, err = a.ResumeSession(p, l)
		require.NoError(t, err)
		require.Equal(t, firstThread, resume.ResumeID)
		restarted, err := a.Command(resume, l)
		require.NoError(t, err)
		require.NotNil(t, restarted.Project)
		require.True(t, strings.HasSuffix(restarted.Project.Command, " resume "+firstThread))
		got, err := (Reader{}).LocateTranscript(p.Transcript.Path)
		require.NoError(t, err)
		require.Equal(t, file, got)
		l.PolicyMounted = nil
		require.False(t, a.Ready(p, l))
		other := p
		other.User = "bob"
		require.Error(t, a.ReleaseProvisioned(other))
		require.Error(t, a.CheckProfile(other))
		require.NoError(t, a.ReleaseProvisioned(p))
		require.NoDirExists(t, p.Transcript.Path)
		require.FileExists(t, target)
	}
}
