package daemon

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

const ccTemplate = "backend: claude-code\ninherit: [instructions, skills, settings, memory]\n" +
	"startup:\n  command: run\n  ready_pattern: READY\n  ready_timeout: 5s\n" +
	"transcript:\n  format: claude-code\n"

func TestTemplatesAreListedEachOnItsOwnAndReadNotWritten(t *testing.T) {
	templates := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(templates, "cc.yaml"), []byte(ccTemplate), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(templates, "old.yaml"), []byte("name: old\n"+ccTemplate), 0o600))
	f := compiledBackends().newTemplateFiles(fixed(config.Orchestrator{ProfilesDir: templates}))

	got, err := f.Templates()
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, apitypes.TemplateJSON{Name: "cc", Backend: "claude-code"}, got[0])
	assert.Equal(t, "old", got[1].Name)
	assert.Contains(t, got[1].Error, "ADR-0065", "an old profile is shown with why, not hiding the others")

	one, err := f.Template("cc")
	require.NoError(t, err)
	assert.Equal(t, ccTemplate, one.Text)
	assert.Equal(t, "claude-code", one.Backend)
	for _, bad := range []string{"absent", "../cc", ".hidden", "a/b"} {
		_, err := f.Template(bad)
		assert.ErrorIs(t, err, apitypes.ErrNotFound, bad)
	}
}
