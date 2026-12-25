package temp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/backend/codex"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
)

type loginStarter struct {
	home string
	fail bool
}

func (s *loginStarter) Ensure(_ context.Context, p core.Profile) (bool, error) {
	_, err := (codex.Adapter{}).Command(p, backend.Launch{Home: s.home, Hook: "false", MCPServer: "pao", MCPURL: "http://localhost/mcp"})
	if err == nil && s.fail {
		return false, errors.New("terminal failed")
	}
	return err == nil, err
}

func TestSharedRecipeLifecycle(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	require.NoError(t, os.Mkdir(filepath.Join(home, ".codex"), 0700))
	login := filepath.Join(home, ".codex", "auth.json")
	require.NoError(t, os.WriteFile(login, []byte("{}"), 0600))
	e := newEnv(t, map[string]string{"researcher": `name: researcher
account: work
share_login: true
tags: [research]
profile:
  backend: codex
  inherit: [instructions, mcp, skills, settings]
  startup:
    command: codex -c forced_login_method=chatgpt
    ready_pattern: 'for shortcuts'
    ready_timeout: 120s
  transcript:
    format: codex
workdir:
  files:
    notes.md: hello
`})
	m := e.m
	path := filepath.Join(t.TempDir(), "temps.json")
	var err error
	m.Book, err = LoadBook(path)
	require.NoError(t, err)
	a := codex.Adapter{}
	m.Locate = func(_ string, p core.Profile) (string, bool) { return a.TranscriptDir(home, p), true }
	workspace := "11111111-1111-4111-8111-111111111111"
	m.ResolveLogin = func(p *core.Profile) error {
		p.WorkspaceID, p.LoginOwner = workspace, "alice"
		return a.CheckProfile(*p)
	}
	m.ReleaseLogin = a.ReleaseRecipe
	starter := &loginStarter{home: home}
	m.Starter = starter
	ctx := t.Context()
	for _, req := range []SpawnRequest{
		{Requester: access.Operator, User: "carol"},
		{Requester: access.Agent("boss")},
		{Requester: access.Operator, Seed: "latest"},
	} {
		req.Name, req.Recipe = "bad", "researcher"
		_, err := m.Spawn(ctx, req)
		require.Error(t, err)
		require.NoDirExists(t, m.Workdirs.Dir("bad"))
	}
	left := e.spawn(t, "left")
	right := e.spawn(t, "right")
	require.NotEqual(t, left.Transcript.Path, right.Transcript.Path)
	m.Registry = registry.New()
	m.Book, err = LoadBook(path)
	require.NoError(t, err)
	original := workspace
	workspace = "22222222-2222-4222-8222-222222222222"
	_, _, err = m.Restore("left")
	require.Error(t, err)
	workspace = original
	for _, p := range []core.Profile{left, right} {
		restored, ok, err := m.Restore(p.Name)
		require.NoError(t, err)
		require.True(t, ok)
		require.Equal(t, p.WorkspaceID, restored.WorkspaceID)
		require.Equal(t, p.User, restored.LoginOwner)
		_, err = m.Kill(ctx, KillRequest{Name: p.Name, Requester: access.Operator})
		require.NoError(t, err)
		require.NoDirExists(t, p.Transcript.Path)
		require.FileExists(t, login)
	}
	starter.fail = true
	_, err = m.Spawn(ctx, SpawnRequest{Recipe: "researcher", Name: "left", Requester: access.Operator})
	require.ErrorContains(t, err, "terminal failed")
	require.NoDirExists(t, left.Transcript.Path)
	starter.fail = false
	e.spawn(t, "left")
	m.ReleaseLogin = func(core.Profile) error { return errors.New("temporary cleanup failure") }
	_, err = m.Kill(ctx, KillRequest{Name: "left", Requester: access.Operator})
	require.NoError(t, err)
	require.DirExists(t, left.Transcript.Path)
	m.Book, err = LoadBook(path)
	require.NoError(t, err)
	require.True(t, m.Recorded("left"))
	_, ok, err := m.Restore("left")
	require.Error(t, err)
	require.False(t, ok)
	_, err = m.Spawn(ctx, SpawnRequest{Recipe: "researcher", Name: "left", Requester: access.Operator})
	require.ErrorContains(t, err, "cleanup pending")
	m.ReleaseLogin = a.ReleaseRecipe
	m.ReclaimOrphans(ctx)
	require.False(t, m.Recorded("left"))
	require.NoDirExists(t, left.Transcript.Path)
	require.FileExists(t, login)
	e.spawn(t, "left")
}
