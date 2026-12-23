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

func TestManagedWorkerCommand(t *testing.T) {
	p, l := fixture(t, t.TempDir())
	p.AssignedHome, p.Mode = true, core.ModeAuto
	p.Account, p.WorkspaceID = "work", "11111111-1111-4111-8111-111111111111"
	l.MCPURL = "http://localhost/mcp"
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	require.NoError(t, os.WriteFile(filepath.Join(bin, "codex"), nil, 0700))
	lease := t.TempDir()
	socket := filepath.Join(t.TempDir(), "agent's socket")
	a := Adapter{}
	p.Startup.Command = "codex" + chatLogin + editOption + shellOption
	for _, change := range []func(*core.Profile, *backend.Launch){
		func(q *core.Profile, _ *backend.Launch) { q.Mode = core.ModeAsk },
		func(q *core.Profile, _ *backend.Launch) { q.AssignedHome = false },
		func(q *core.Profile, _ *backend.Launch) { q.Startup.Command = "codex" + editOption + shellOption },
		func(q *core.Profile, _ *backend.Launch) { q.Startup.Command = "codex" + chatLogin },
		func(_ *core.Profile, u *backend.Launch) { u.MCPURL = "" },
	} {
		q, u := p, l
		change(&q, &u)
		_, err := a.command(q, u, socket, lease)
		require.ErrorContains(t, err, "managed Codex")
	}
	for _, bad := range []string{"", "relative", "/tmp/../other", "/tmp/sock\n"} {
		_, err := a.command(p, l, bad, lease)
		require.ErrorContains(t, err, "managed Codex")
		_, err = a.command(p, l, socket, bad)
		require.ErrorContains(t, err, "managed Codex")
	}
	_, err := a.command(p, l, socket, lease)
	require.ErrorContains(t, err, "ChatGPT login")
	require.NoError(t, os.WriteFile(filepath.Join(p.Transcript.Path, "live", "auth.json"), []byte("{}"), 0600))
	for _, model := range []string{"", " -m test-1.0", " --model test-1.0"} {
		p.Startup.Command = "codex" + chatLogin + model + editOption + shellOption
		start, err := a.command(p, l, socket, lease)
		require.NoError(t, err)
		require.Equal(t, "exit 1", start.Command)
		require.NotNil(t, start.Project)
		cmd := start.Project.Command
		require.Contains(t, cmd, " login status")
		require.Contains(t, cmd, "forced_chatgpt_workspace_id="+p.WorkspaceID)
		require.Contains(t, cmd, " -c approval_policy=never")
		require.Equal(t, model != "", strings.Contains(cmd, `model="test-1.0"`))
		require.NotContains(t, cmd, " --model ")
		require.NotContains(t, cmd, " --ask-for-approval ")
		uri := "unix://" + backend.ShellQuote(socket)
		require.Contains(t, cmd, "flock -n -F "+backend.ShellQuote(lease)+" sh -c ")
		require.Contains(t, cmd, "app-server --strict-config --listen "+strings.TrimPrefix(backend.ShellQuote(uri), "'"))
		require.Contains(t, cmd, "--remote "+uri)
		local, err := a.Command(p, l)
		require.NoError(t, err)
		require.NotContains(t, local.Project.Command, "--remote")
		require.Contains(t, local.Project.Command, model+" -c model_provider=openai")
	}
}
