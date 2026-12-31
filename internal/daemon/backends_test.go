package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/launch"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/temp"
	"github.com/yaad-index/personal-agent-orchestrator/internal/workfile"
)

func profilesOnBackends(t *testing.T, backends map[string]string) *temp.Manager {
	t.Helper()
	dir := t.TempDir()
	for name, backend := range backends {
		text := "backend: " + backend + "\nstartup:\n  command: run\n  ready_pattern: R\n  ready_timeout: 5s\n" +
			"transcript:\n  format: claude-code\nworkdir:\n  files:\n    README.md: hi\n"
		require.NoError(t, os.WriteFile(filepath.Join(dir, name+".yaml"), []byte(text), 0o600))
	}
	return &temp.Manager{LaunchProfiles: func() (*launch.Set, error) { return launch.LoadDir(dir) }}
}

func TestTheNodePageGroupsTemplatesAgentsAndLaunchProfilesByBackend(t *testing.T) {
	reg := registry.New()
	require.NoError(t, reg.AddTemp(core.Profile{Name: "notes", Backend: "claude-code", Account: "team"}, registry.TempInfo{Profile: "sonnet"}))
	require.NoError(t, reg.AddTemp(core.Profile{Name: "coder", Backend: "other-cli"}, registry.TempInfo{Profile: "oc"}))
	require.NoError(t, reg.AddTemp(core.Profile{Name: "tmp-1", Backend: "claude-code"}, registry.TempInfo{Profile: "researcher"}))
	require.NoError(t, reg.SetState("notes", core.Running))
	got, err := backendsOf(reg, profilesOnBackends(t, map[string]string{"researcher": "claude-code"}))()
	require.NoError(t, err)
	require.Len(t, got, 2, "a template that would not load is left out, not listed under an empty backend")
	assert.Equal(t, apitypes.BackendJSON{Name: "claude-code",
		Templates: []apitypes.BackendTemplateJSON{{Name: "researcher"}},
		Agents: []apitypes.BackendAgentJSON{
			{Name: "notes", Profile: "sonnet", Account: "team", State: "running"},
			{Name: "tmp-1", Profile: "researcher", State: "stopped"},
		},
		LaunchProfiles: []string{"researcher"}}, got[0], "in order of name")
	assert.Equal(t, apitypes.BackendJSON{Name: "other-cli",
		Templates:      []apitypes.BackendTemplateJSON{},
		Agents:         []apitypes.BackendAgentJSON{{Name: "coder", Profile: "oc", State: "stopped"}},
		LaunchProfiles: []string{}}, got[1])
}

func TestTheNodePageShowsBackendsWithoutTemplatesOrLaunchProfiles(t *testing.T) {
	reg := registry.New()
	require.NoError(t, reg.AddTemp(core.Profile{Name: "a", Backend: "claude-code"}, registry.TempInfo{}))

	got, err := backendsOf(reg, nil)()
	require.NoError(t, err)
	assert.Equal(t, []apitypes.BackendJSON{{Name: "claude-code", Templates: []apitypes.BackendTemplateJSON{},
		Agents: []apitypes.BackendAgentJSON{{Name: "a", State: "stopped"}}, LaunchProfiles: []string{}}}, got)

	m := &temp.Manager{LaunchProfiles: func() (*launch.Set, error) { return nil, errors.New("bad profile") }}
	got, err = backendsOf(reg, m)()
	require.NoError(t, err, "profiles that do not read leave the rest shown")
	assert.Len(t, got, 1)
}

func TestWhatABackendKeepsInAWorkingDirectoryIsNeverReadOut(t *testing.T) {
	assert.Contains(t, compiledBackends().keptDirs, ".claude", "the adapter's directory reaches the file reader")
	wd := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(wd, ".claude"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(wd, ".claude", "settings.json"), []byte("{}"), 0o600))
	_, err := workfile.Read(wd, ".claude/settings.json", compiledBackends().keptDirs, 1<<10)
	assert.ErrorIs(t, err, workfile.ErrNoFile)
}
