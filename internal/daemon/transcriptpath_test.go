package daemon

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

func claudeProfile(workdir, path string) core.Profile {
	return core.Profile{Name: "a", Workdir: workdir, Transcript: core.Transcript{Format: "claude-code", Path: path}}
}

func TestResolveTranscriptDerivesFromHome(t *testing.T) {
	nb := compiledBackends()
	home, err := os.UserHomeDir()
	require.NoError(t, err)
	wd := "/srv/pao/homes/abc"
	for name, stored := range map[string]string{
		"blank": "",
		"stale": filepath.Join(home, ".claude", "projects", "-srv-pao-homes-abc"),
	} {
		t.Run(name, func(t *testing.T) {
			got, err := nb.resolveTranscript(claudeProfile(wd, stored))
			require.NoError(t, err)
			want, ok := nb.locate("claude-code", claudeProfile(wd, ""))
			require.True(t, ok)
			assert.Equal(t, want, got.Transcript.Path)
			assert.NotEqual(t, stored, got.Transcript.Path)
		})
	}
}

func TestResolveTranscriptRefusesUnresolvable(t *testing.T) {
	nb := compiledBackends()
	_, err := nb.resolveTranscript(claudeProfile("", ""))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "transcript path cannot be resolved")
	got, err := nb.resolveTranscript(claudeProfile("", "/explicit/dir"))
	require.NoError(t, err)
	assert.Equal(t, "/explicit/dir", got.Transcript.Path)
}
