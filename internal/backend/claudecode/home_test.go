package claudecode

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// TestAnAgentsOwnHomeIsMadeReadyPastTheFirstRun pins the agent's own home:
// private, told to the backend, and started past the question a first run
// asks, which no agent can answer; what the agent writes there later stays.
func TestAnAgentsOwnHomeIsMadeReadyPastTheFirstRun(t *testing.T) {
	home := t.TempDir()
	p := core.Profile{Name: "a", Backend: "claude-code", Workdir: "/srv/a"}
	h, err := Adapter{}.HarnessHome(p, home)
	require.NoError(t, err)
	assert.Equal(t, ConfigDir(home, p), h.Dir)
	assert.Equal(t, []string{"CLAUDE_CONFIG_DIR=" + h.Dir}, h.Env)
	for _, d := range []string{filepath.Dir(h.Dir), h.Dir} {
		fi, err := os.Stat(d)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o700), fi.Mode().Perm(), d)
	}
	state := filepath.Join(h.Dir, ".claude.json")
	b, err := os.ReadFile(state)
	require.NoError(t, err)
	assert.JSONEq(t, `{"hasCompletedOnboarding":true}`, string(b))
	fi, err := os.Stat(state)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), fi.Mode().Perm())
	assert.Empty(t, h.Shown, "a profile that inherits nothing is shown nothing of the user's")
	assert.Len(t, h.Managed, len(userFiles))

	require.NoError(t, os.WriteFile(state, []byte(`{"hasCompletedOnboarding":true,"numStartups":3}`), 0o600))
	_, err = Adapter{}.HarnessHome(p, home)
	require.NoError(t, err)
	b, err = os.ReadFile(state)
	require.NoError(t, err)
	assert.Contains(t, string(b), "numStartups", "its own state is kept at its next start")
}

// TestAnAgentsOwnHomeShowsWhatItsProfileInheritsOfTheUsers pins which of the
// user's files each inherited category shows, only those that are there.
func TestAnAgentsOwnHomeShowsWhatItsProfileInheritsOfTheUsers(t *testing.T) {
	home := t.TempDir()
	user := filepath.Join(home, ".claude")
	require.NoError(t, os.MkdirAll(filepath.Join(user, "skills"), 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(user, "plugins"), 0o700))
	for _, f := range []string{"settings.json", "CLAUDE.md"} {
		require.NoError(t, os.WriteFile(filepath.Join(user, f), []byte("{}"), 0o600))
	}
	shown := func(inherit ...string) []string {
		h, err := Adapter{}.HarnessHome(core.Profile{Name: "a", Workdir: "/srv/a", Inherit: inherit}, home)
		require.NoError(t, err)
		var out []string
		for _, s := range h.Shown {
			assert.Equal(t, filepath.Join(h.Dir, filepath.Base(s.From)), s.At)
			out = append(out, filepath.Base(s.From))
		}
		return out
	}
	assert.Equal(t, []string{"settings.json", "plugins"}, shown("settings"))
	assert.Equal(t, []string{"skills"}, shown("skills"), "commands is not there, so not shown")
	assert.Equal(t, []string{"CLAUDE.md"}, shown("instructions"))
	assert.Empty(t, shown("memory"))
}

func TestAProfileInheritingMCPServersIsRefused(t *testing.T) {
	err := Adapter{}.CheckProfile(core.Profile{Backend: "claude-code", Inherit: []string{"mcp"}})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "name the servers in pao's config")
	assert.NoError(t, Adapter{}.CheckProfile(core.Profile{Backend: "claude-code", Inherit: []string{"settings"}}))
	assert.Error(t, backend.Table{"claude-code": Adapter{}}.Check(core.Profile{Backend: "claude-code", Inherit: []string{"mcp"}}), "the table's check runs it")
}

func TestATranscriptPathInTheUsersClaudeHomeIsRefused(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	p := core.Profile{Name: "a", Backend: "claude-code", Workdir: "/srv/a", Transcript: core.Transcript{Path: filepath.Join(home, ".claude", "projects", "-srv-a")}}
	err := Adapter{}.CheckProfile(p)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "remove transcript.path", "it says what to do")
	p.Transcript.Path = TranscriptDir(home, p)
	assert.NoError(t, Adapter{}.CheckProfile(p))
	p.Transcript.Path = filepath.Join(home, ".claude-other", "t.jsonl")
	assert.NoError(t, Adapter{}.CheckProfile(p), "only the user's own Claude Code transcripts")
}

// TestTwoAgentsInOneWorkdirHaveEachAHomeOfItsOwn pins that agents sharing a
// working directory share neither history, settings nor transcripts.
func TestTwoAgentsInOneWorkdirHaveEachAHomeOfItsOwn(t *testing.T) {
	home := t.TempDir()
	a, err := Adapter{}.HarnessHome(core.Profile{Name: "a", Workdir: "/srv/shared"}, home)
	require.NoError(t, err)
	b, err := Adapter{}.HarnessHome(core.Profile{Name: "b", Workdir: "/srv/shared"}, home)
	require.NoError(t, err)
	assert.NotEqual(t, a.Dir, b.Dir)
	assert.NotEqual(t, TranscriptDir(home, core.Profile{Name: "a", Workdir: "/srv/shared"}), TranscriptDir(home, core.Profile{Name: "b", Workdir: "/srv/shared"}))
}

// TestAClaudeAgentWithNoWorkdirIsNoted pins what the operator is told of an
// agent whose transcripts could not be found in its own home: why, and what to
// do. A transcript path in the user's own Claude Code home is refused outright.
func TestAClaudeAgentWithNoWorkdirIsNoted(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	p := core.Profile{Name: "a", Backend: "claude-code", Transcript: core.Transcript{Path: "/var/transcripts/a"}}
	assert.NoError(t, Adapter{}.CheckProfile(p), "the node still loads it")
	assert.Contains(t, Adapter{}.ProfileNote(p), "set workdir")
	assert.Contains(t, backend.Table{"claude-code": Adapter{}}.ProfileNote(p), "set workdir", "through the table")
	p.Transcript.Path = filepath.Join(os.Getenv("HOME"), ".claude", "projects", "-x")
	assert.ErrorContains(t, Adapter{}.CheckProfile(p), "set workdir")
	p.Workdir = "/srv/a"
	p.Transcript.Path = "/var/transcripts/a"
	assert.Empty(t, Adapter{}.ProfileNote(p))
	assert.Empty(t, Adapter{}.ProfileNote(core.Profile{Backend: "claude-code"}), "a template has no workdir of its own")
	_, err := Adapter{}.HarnessHome(core.Profile{Name: "a"}, t.TempDir())
	assert.ErrorContains(t, err, "set workdir", "and its start is refused saying the same")
}
