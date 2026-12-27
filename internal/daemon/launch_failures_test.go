package daemon

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/launch"
	"github.com/yaad-index/personal-agent-orchestrator/internal/temp"
)

const codexTemplate = `backend: codex
account: local
inherit: [instructions, mcp, skills, settings]
instructions: AGENTS.md
startup:
  command: codex -c forced_login_method=chatgpt
  ready_pattern: ready
  ready_timeout: 5s
transcript:
  format: codex
`

func launchFailureClient(t *testing.T, dir string, set *launch.Set) *local.Client {
	t.Helper()
	mgr := &temp.Manager{LaunchProfiles: func() (*launch.Set, error) { return set, nil }}
	server, err := local.New(nil, "test",
		local.WithLaunchProfileFailures(launchProfileFailuresOf(dir, mgr)),
		local.WithLaunchProfiles(compiledBackends().launchProfilesOf(mgr, func() core.Tools { return core.Tools{} })),
	)
	require.NoError(t, err)
	ts := httptest.NewServer(server.Handler())
	t.Cleanup(ts.Close)
	return &local.Client{URL: ts.URL, Token: "test"}
}

func TestConfiguredOnlyProfileExplainsWhyItCannotLaunch(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "existing.yaml"), []byte(codexTemplate), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ok.yaml"), []byte(goodProfileYAML("ok")), 0600))
	o := config.Orchestrator{ProfilesDir: dir}
	set, err := compiledBackends().loadLaunchProfiles(o)
	require.NoError(t, err)
	require.True(t, set.ConfiguredOnly("existing"))
	require.NoError(t, set.Err())
	require.Empty(t, set.Failed())
	client := launchFailureClient(t, dir, set)
	profiles, err := client.LaunchProfiles(t.Context())
	require.NoError(t, err)
	require.Len(t, profiles, 1)
	assert.Equal(t, "ok", profiles[0].Name)
	failed, err := client.LaunchProfileFailures(t.Context())
	require.NoError(t, err)
	require.Len(t, failed, 1)
	assert.Equal(t, "existing.yaml", failed[0].File)
	assert.Contains(t, failed[0].Error, "configured agents only")
	assert.Contains(t, failed[0].Error, "require share_login")
	assert.NotContains(t, failed[0].Error, dir)

	// A template explicitly requesting a fresh workdir remains a config error.
	fresh := codexTemplate + "workdir:\n  files: {README.md: hello}\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "fresh.yaml"), []byte(fresh), 0600))
	set, err = compiledBackends().loadLaunchProfiles(o)
	require.NoError(t, err)
	require.ErrorContains(t, set.Err(), "fresh.yaml")
	assert.False(t, set.ConfiguredOnly("fresh"))
	require.Len(t, set.Failed(), 1)
	failed, err = launchFailureClient(t, dir, set).LaunchProfileFailures(t.Context())
	require.NoError(t, err)
	require.Len(t, failed, 2)
	assert.ElementsMatch(t, []string{"existing.yaml", "fresh.yaml"}, []string{failed[0].File, failed[1].File})
}

func TestLaunchProfileFailureReasons(t *testing.T) {
	const base = `backend: claude-code
startup:
  command: run
  ready_pattern: ready
  ready_timeout: 5s
transcript:
  format: claude-code
`
	for _, tc := range []struct {
		name, body, reason string
		tagged             bool
	}{
		{"account", base + "account: missing\n", `account "missing" is not a configured account`, false},
		{"login", codexTemplate + "share_login: true\n", "requires an account with workspace_id and login_owner", false},
		{"backend", `backend: other
inherit: [instructions, mcp, skills, settings, memory]
startup:
  command: run
  ready_pattern: ready
  ready_timeout: 5s
transcript:
  format: claude-code
`, "cannot turn its tools off", false},
		{"delivery", base, "names no instructions file", true},
		{"skill-name", base + "instructions: AGENTS.md\n", `skill "reports"`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := config.Orchestrator{
				ProfilesDir: t.TempDir(),
				Accounts:    []config.Account{{Name: "local"}},
				Tags:        map[string]config.Bundle{"team": {Skills: []string{"reports"}}},
			}
			if tc.name == "backend" {
				o.ProfileDefaults.Tools.Disable = &[]string{"AskUserQuestion"}
			}
			require.NoError(t, os.WriteFile(filepath.Join(o.ProfilesDir, "test.yaml"), []byte(tc.body), 0600))
			nb := compiledBackends()
			raw, err := launch.LoadDirWithLoader(o.ProfilesDir, nb.Loader)
			require.NoError(t, err)
			require.NoError(t, raw.Err())
			require.Equal(t, []string{"test"}, raw.Names())
			if tc.tagged {
				// Templates have no tags. Supply launch tags to exercise both skill checks.
				raw.Drop(func(p core.Profile) error {
					p.Tags = []string{"team"}
					return nb.checkLaunchProfile(p, o)
				})
			} else {
				raw, err = nb.loadLaunchProfiles(o)
				require.NoError(t, err)
			}
			require.Empty(t, raw.Names())
			failures, err := launchFailureClient(t, o.ProfilesDir, raw).LaunchProfileFailures(t.Context())
			require.NoError(t, err)
			require.Len(t, failures, 1)
			assert.Equal(t, "test.yaml", failures[0].File)
			assert.Contains(t, failures[0].Error, tc.reason)
			assert.NotContains(t, failures[0].Error, o.ProfilesDir)
		})
	}
}
